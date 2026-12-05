//go:build !windows

package interval

import "errors"

// TrustedSingBoxPath 在非 Windows 平台不可用。
func TrustedSingBoxPath() (string, error) {
	return "", errors.New("ProgramData 部署仅支持 Windows")
}
