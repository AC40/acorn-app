//go:build !linux

package sandbox

import "context"

// watchNames: only Linux tells without a file kept open. The clock does it.
func watchNames(context.Context, chan<- struct{}, func(string) bool) func([]string) {
	return func([]string) {}
}
