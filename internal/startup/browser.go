package startup

import (
	"context"
	"io"
	"os/exec"
	"runtime"
	"time"
)

func OpenBrowser(url string) bool {
	commands := [][2][]string{}
	switch runtime.GOOS {
	case "windows":
		commands = append(commands, [2][]string{{"cmd"}, {"/c", "start", url}})
	case "darwin":
		commands = append(commands, [2][]string{{"open"}, {url}})
	default:
		commands = append(commands, [2][]string{{"xdg-open"}, {url}}, [2][]string{{"gio"}, {"open", url}})
	}
	for _, item := range commands {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		command := exec.CommandContext(ctx, item[0][0], item[1]...)
		command.Stdin = nil
		command.Stdout = io.Discard
		command.Stderr = io.Discard
		err := command.Run()
		cancel()
		if err == nil {
			return true
		}
	}
	return false
}
