//go:build !linux

package sandbox

import "context"

func watchNames(context.Context, chan<- struct{}, func(string) bool) func([]string) {
	return func([]string) {}
}
