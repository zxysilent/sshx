//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/windows"
	"golang.org/x/term"
)

// startShell 在 Windows 控制台打开远端 PTY，退出时恢复本地控制台模式。
func startShell(client *ssh.Client) (shellErr error) {
	// 1. 检查本地输入输出并读取窗口大小。
	input := int(os.Stdin.Fd())
	output := int(os.Stdout.Fd())
	if !term.IsTerminal(input) {
		return errors.New("startShell: standard input must be a Windows console")
	}
	var outputMode uint32
	if err := windows.GetConsoleMode(windows.Handle(output), &outputMode); err != nil {
		return fmt.Errorf("startShell: standard output must be a Windows console: %w", err)
	}
	width, height, err := term.GetSize(output)
	if err != nil {
		return fmt.Errorf("startShell: get console window size: %w", err)
	}

	// 2. 向远端申请与本地窗口同尺寸的 PTY。
	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("startShell: create SSH session: %w", err)
	}
	defer session.Close()
	if err := session.RequestPty("xterm-256color", height, width, ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}); err != nil {
		return fmt.Errorf("startShell: request remote PTY: %w", err)
	}

	// 3. 让控制键发给远端，并让本地控制台处理远端发回的 VT 序列。
	inputState, err := term.MakeRaw(input)
	if err != nil {
		return fmt.Errorf("startShell: set console input to raw mode: %w", err)
	}
	defer func() {
		if err := term.Restore(input, inputState); err != nil {
			shellErr = errors.Join(shellErr, fmt.Errorf("startShell: restore console input mode: %w", err))
		}
	}()
	vtOutputMode := outputMode | windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING
	if err := windows.SetConsoleMode(windows.Handle(output), vtOutputMode); err != nil {
		return fmt.Errorf("startShell: enable console VT output: %w", err)
	}
	defer func() {
		if err := windows.SetConsoleMode(windows.Handle(output), outputMode); err != nil {
			shellErr = errors.Join(shellErr, fmt.Errorf("startShell: restore console output mode: %w", err))
		}
	}()

	// 4. 启动交互 shell。SSH 库在会话结束时关闭输入转发管道，仍在等待按键的读取随 CLI 退出。
	session.Stdin = os.Stdin
	session.Stdout = os.Stdout
	session.Stderr = os.Stderr
	if err := session.Shell(); err != nil {
		return fmt.Errorf("startShell: start remote shell: %w", err)
	}

	// 5. 等待远端 shell 退出，有窗口尺寸变化时通知远端。
	done := make(chan error, 1)
	go func() {
		done <- session.Wait()
	}()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	resize := ticker.C
	for {
		select {
		case err := <-done:
			if err != nil {
				return fmt.Errorf("startShell: remote shell exited: %w", err)
			}
			return nil
		case <-resize:
			nextWidth, nextHeight, err := term.GetSize(output)
			if err != nil || (nextWidth == width && nextHeight == height) {
				continue
			}
			if err := session.WindowChange(nextHeight, nextWidth); err != nil {
				// 会话关闭时尺寸通知可能失败，继续等待远端的真实退出结果。
				ticker.Stop()
				resize = nil
				continue
			}
			width, height = nextWidth, nextHeight
		}
	}
}
