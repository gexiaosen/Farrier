// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gexiaosen/farrier/internal/model"
)

const installerTimeout = 5 * time.Minute

// runInstallerPackage executes a verified MSI or NSIS package silently and
// maps its exit status to a JobResult status.
func runInstallerPackage(kind, staged string, job model.Job) (status, warning, errMsg string) {
	f, err := os.Open(staged)
	if err != nil {
		return model.JobFailed, "", fmt.Sprintf("open installer: %v", err)
	}
	defer f.Close()
	head := make([]byte, 8)
	n, _ := f.Read(head)
	head = head[:n]
	switch kind {
	case model.InstallKindMSI:
		msiMagic := []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}
		if !bytes.Equal(head, msiMagic) {
			return model.JobFailed, "", "staged file is not a valid MSI package (bad OLE header)"
		}
		return runMSI(staged, job)
	case model.InstallKindNSIS:
		if !bytes.HasPrefix(head, []byte("MZ")) {
			return model.JobFailed, "", "staged file is not a valid NSIS installer (not a PE executable)"
		}
		return runNSIS(staged, job)
	default:
		return model.JobFailed, "", fmt.Sprintf("unsupported installer kind %q", kind)
	}
}

func runMSI(staged string, job model.Job) (status, warning, errMsg string) {
	logPath := installerLogPath("msi-" + safeName(job.JobID) + ".log")
	args := []string{"/i", staged, "/qn", "/norestart"}
	if logPath != "" {
		args = append(args, "/l*v", logPath)
	}
	ctx, cancel := context.WithTimeout(context.Background(), installerTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "msiexec.exe", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return model.JobFailed, "", fmt.Sprintf("MSI 安装超时（%s），安装可能仍在后台进行；日志：%s", installerTimeout, logPath)
	}
	if runErr == nil {
		return model.JobOK, "", ""
	}
	code := 1
	var ee *exec.ExitError
	if errors.As(runErr, &ee) {
		code = ee.ExitCode()
	}
	switch code {
	case 3010:
		return model.JobOK, "MSI 安装完成，需要重启系统后生效", ""
	case 1641:
		return model.JobOK, "MSI 安装完成并已请求重启系统", ""
	case 1618:
		return model.JobFailed, "", "另一个 Windows Installer 安装正在进行，请稍后重试（MSI 退出码 1618）"
	case 1603, 1925:
		return model.JobFailed, "", fmt.Sprintf("MSI 安装失败（退出码 %d）：通常需要管理员权限，请以管理员身份运行 Farrier 后重试（日志：%s）", code, logPath)
	case 1638:
		return model.JobFailed, "", fmt.Sprintf("MSI 安装失败（退出码 %d）：已安装另一版本，无法升级（日志：%s）", code, logPath)
	default:
		return model.JobFailed, "", fmt.Sprintf("MSI 安装失败（退出码 %d），日志：%s", code, logPath)
	}
}

func runNSIS(staged string, job model.Job) (status, warning, errMsg string) {
	ctx, cancel := context.WithTimeout(context.Background(), installerTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, staged, "/S")
	cmd.Dir = filepath.Dir(staged)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return model.JobFailed, "", fmt.Sprintf("NSIS 安装超时（%s），安装可能仍在后台进行", installerTimeout)
	}
	if runErr == nil {
		return model.JobOK, "", ""
	}
	code := 1
	var ee *exec.ExitError
	if errors.As(runErr, &ee) {
		code = ee.ExitCode()
	}
	detail := strings.TrimSpace(out.String())
	if len(detail) > 300 {
		detail = detail[len(detail)-300:]
	}
	msg := fmt.Sprintf("NSIS 安装失败（退出码 %d）", code)
	if detail != "" {
		msg += "：" + detail
	}
	return model.JobFailed, "", msg
}

// installerLogPath returns a writable log file path for diagnostics. Failure
// to create the directory is not fatal; the MSI log switch is simply omitted.
func installerLogPath(name string) string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "Farrier", "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	return filepath.Join(dir, name)
}
