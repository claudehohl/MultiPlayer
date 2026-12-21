// zigcc is the C toolchain for building the Linux binary on Windows: one
// program that acts as cc, ar or ranlib depending on the name it is called by
// (zigcc.exe, zigar.exe, zigranlib.exe - tools\build-linux.ps1 copies it).
//
// Why a program and not a .cmd file: CMake, FFmpeg's configure (under MSYS2)
// and go's cgo all start the compiler themselves, and only an .exe is
// something every one of them can start.
//
// The layout is fixed relative to the executable: the Zig compiler is named
// in ZIG, the Debian sysroot with the X11/GL/ALSA headers and libraries lies
// next to bin\ as ..\sysroot.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// target is the oldest glibc the sysroot's libraries were built for (Debian 11
// for amd64, Debian 12 for the Raspberry Pi). Zig links against its own libc
// stubs for that version, so the binary runs on every distribution with that
// glibc or newer. MP_ARCH picks the pair: amd64, unless it says arm64.
func target() (zigTarget, libDir string) {
	if os.Getenv("MP_ARCH") == "arm64" {
		return "aarch64-linux-gnu.2.36", "aarch64-linux-gnu"
	}
	return "x86_64-linux-gnu.2.31", "x86_64-linux-gnu"
}

func main() {
	zig := os.Getenv("ZIG")
	if zig == "" {
		fmt.Fprintln(os.Stderr, "zigcc: ZIG is not set")
		os.Exit(2)
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "zigcc:", err)
		os.Exit(2)
	}
	sysroot := filepath.Join(filepath.Dir(exe), "..", "sysroot", "usr")

	name := strings.TrimSuffix(strings.ToLower(filepath.Base(os.Args[0])), ".exe")
	var args []string
	switch name {
	case "zigar":
		args = []string{"ar"}
	case "zigranlib":
		args = []string{"ranlib"}
	default:
		zigTarget, libDir := target()
		args = []string{"cc", "-target", zigTarget,
			"-isystem", filepath.Join(sysroot, "include"),
			"-L" + filepath.Join(sysroot, "lib", libDir)}
	}
	args = append(args, os.Args[1:]...)

	cmd := exec.Command(zig, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			os.Exit(ee.ExitCode())
		}
		fmt.Fprintln(os.Stderr, "zigcc:", err)
		os.Exit(2)
	}
}
