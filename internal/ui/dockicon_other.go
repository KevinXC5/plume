//go:build !darwin

package ui

func applyPlatformAppIcon(_ bool) {}

func isPlatformAppHidden() bool { return false }

func watchPlatformAppVisibility(_, _ func()) {}
