//go:build !unix

package hc

import "os/exec"

func ownGroup(*exec.Cmd) {}
