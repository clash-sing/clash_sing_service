//go:build !windows

package interval

import "errors"

// ProgramDataBinDir 在非 Windows 平台不可用。
func ProgramDataBinDir() (string, error) {
	return "", errors.New("ProgramData 部署仅支持 Windows")
}

func validateAdminPath(string) error {
	return errors.New("ProgramData 部署仅支持 Windows")
}

func ensureProgramDataBinDir() (string, error) {
	return "", errors.New("ProgramData 部署仅支持 Windows")
}

func setProgramDataACL(string) error {
	return errors.New("ProgramData 部署仅支持 Windows")
}

func hasReparsePoint(string) (bool, error) {
	return false, errors.New("ProgramData 部署仅支持 Windows")
}

// CleanupProgramData 非 Windows 无部署目录，直接成功。
func CleanupProgramData() error {
	return nil
}
