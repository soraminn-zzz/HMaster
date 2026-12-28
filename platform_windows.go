//go:build windows

package main

import "github.com/soraminn-zzz/HMaster/internal/macro"

func newPlatform() (macro.InputSender, macro.KeyStateReader, macro.TargetInspector) {
	p := macro.NewWin32Platform()
	return p, p, p
}
