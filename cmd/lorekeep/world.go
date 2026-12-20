package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"lorekeep/internal/world"
)

const (
	worldUsage = "usage: lorekeep world validate <dir> [--strict]"
	strictFlag = "--strict"
)

// worldCmd runs `world validate`: it prints every problem of the world in
// dir and fails if any is an error, or any at all with --strict (TD-11).
func worldCmd(args []string, out io.Writer) error {
	dir, strict, err := validateArgs(args)
	if err != nil {
		return err
	}
	def, err := world.Load(os.DirFS(dir))
	if err != nil {
		return err
	}
	problems := world.Validate(def)
	failing := 0
	for _, p := range problems {
		if _, err := fmt.Fprintln(out, p); err != nil {
			return err
		}
		if !p.Warning || strict {
			failing++
		}
	}
	if failing > 0 {
		return fmt.Errorf("world validate: %d of %d problems fail the check", failing, len(problems))
	}
	_, err = fmt.Fprintf(out, "world validate: %s is valid, %d warnings\n", dir, len(problems))
	return err
}

// validateArgs reads `validate <dir> [--strict]`, with the flag before or
// after the directory.
func validateArgs(args []string) (dir string, strict bool, err error) {
	if len(args) == 0 || args[0] != "validate" {
		return "", false, errors.New(worldUsage)
	}
	for _, a := range args[1:] {
		switch {
		case a == strictFlag:
			strict = true
		case dir == "" && a != "" && a[0] != '-':
			dir = a
		default:
			return "", false, errors.New(worldUsage)
		}
	}
	if dir == "" {
		return "", false, errors.New(worldUsage)
	}
	return dir, strict, nil
}

// loadWorld loads the world in dir and refuses one with an error-level
// problem, so the server never runs a world that `world validate` rejects.
func loadWorld(dir string) (*world.Definition, error) {
	def, err := world.Load(os.DirFS(dir))
	if err != nil {
		return nil, err
	}
	for _, p := range world.Validate(def) {
		if !p.Warning {
			return nil, fmt.Errorf("world %s: %s (run lorekeep world validate %s)", dir, p, dir)
		}
	}
	return def, nil
}
