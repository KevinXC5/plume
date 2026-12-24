//go:build !darwin

package ui

func applyPlatformAppIcon(_ bool) {}

func applyPlatformDockHidden(_, _ bool) {}

func activatePlatformApp() {}

func isPlatformAppHidden() bool { return false }

func watchPlatformAppVisibility(_, _ func()) {}
