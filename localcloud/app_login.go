package main

import (
	"os"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v2/pkg/options"
	"localcloud/engine/core"
)

const loginFlag = "--poorcloud-login"

var loginPending atomic.Bool
var loginMu sync.Mutex

func init()                            { loginPending.Store(isLoginLaunch(os.Args[1:])) }
func isLoginLaunch(args []string) bool { return slices.Contains(args, loginFlag) }

func loginStartState(login bool) options.WindowStartState {
	if login {
		if cfg, err := core.LoadConfig(); err == nil && cfg.Recovery != nil && cfg.Recovery.StartMinimized {
			return options.Minimised
		}
	}
	return options.Normal
}

// ConsumeLoginLaunch returns true once per login process, even across UI reloads.
func (a *App) ConsumeLoginLaunch() bool { return loginPending.Swap(false) }

func (a *App) LoginEnabled() (bool, error) {
	loginMu.Lock()
	defer loginMu.Unlock()
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	return loginRegistration(exe, nil)
}

func (a *App) SetLoginEnabled(enabled bool) error {
	loginMu.Lock()
	defer loginMu.Unlock()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	_, err = loginRegistration(exe, &enabled)
	return err
}
