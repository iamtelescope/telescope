package main

import (
	"errors"
	"net/url"
	"os/exec"
	"runtime"
)

func openBrowser(addr string) error {
	u, err := url.Parse(addr)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("only an http or https address is opened")
	}
	var c *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		c = exec.Command("open", addr)
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", addr)
	default:
		c = exec.Command("xdg-open", addr)
	}
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }()
	return nil
}
