package main

import (
	"fmt"
	"os"
	"path/filepath"

	"acorn/eval/life"
	"acorn/eval/month"
)

var heldSets = map[string]func(src string) error{
	"month": func(src string) error { _, err := month.Parse(src); return err },
	"life":  func(src string) error { _, err := life.Parse(src); return err },
}

func packMain(do string, args []string) {
	if len(args) != 2 || heldSets[args[0]] == nil {
		fail("say which held set and which file, for example: eval " + do + " month /tmp/held.month")
	}
	if err := packHeld(do, args[0], filepath.Join("eval", args[0], "sets", "held.packed"), args[1]); err != nil {
		fail(err.Error())
	}
}

func packHeld(do, test, packed, text string) error {
	if do == "unpack" {
		b, err := os.ReadFile(packed)
		if err != nil {
			return err
		}
		src, err := month.Unpack(b)
		if err != nil {
			return err
		}
		return os.WriteFile(text, []byte(src), 0o600)
	}
	src, err := os.ReadFile(text)
	if err != nil {
		return err
	}
	if err := heldSets[test](string(src)); err != nil {
		return fmt.Errorf("%s: %w", text, err)
	}
	return os.WriteFile(packed, month.Pack(string(src)), 0o644)
}
