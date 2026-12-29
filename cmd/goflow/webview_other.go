//go:build !windows

package main

import (
	"context"
	"errors"
)

type embeddedPageWindow struct {
	Done <-chan error
}

func webView2RuntimeVersion() (string, bool) {
	return "", false
}

func startEmbeddedWebView(ctx context.Context, targetURL, dataPath, title string, debug bool, onExit func()) (*embeddedPageWindow, error) {
	return nil, errors.New("WebView2 is available only on Windows")
}

func hideGoFlowConsoleForDesktop() {}
