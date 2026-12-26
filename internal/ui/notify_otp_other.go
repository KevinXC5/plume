//go:build !darwin

package ui

func installPlatformOTPNotificationSupport(_ func(code string)) {}

func sendPlatformOTPNotification(_, _, _, _, _, _ string, _ bool) (bool, error) {
	return false, nil
}
