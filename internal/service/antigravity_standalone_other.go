//go:build !linux

package service

import "context"

func (p *gravityProvider) terminalDirectory() bool { return false }

func (p *gravityProvider) addTerminals(context.Context, *gravityDirectory, map[string]bool) error {
	return nil
}
