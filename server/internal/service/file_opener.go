package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type FileOpenerOption struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Icon      string `json:"icon"`
	Available bool   `json:"available"`
}

type FileOpenerSettings struct {
	Selected string             `json:"selected"`
	Options  []FileOpenerOption `json:"options"`
}

type LocalFileOpenRequest struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

var fileOpenerCatalog = []FileOpenerOption{
	{ID: "system", Name: "系统默认", Icon: "system"},
	{ID: "cursor", Name: "Cursor", Icon: "cursor"},
	{ID: "vscode", Name: "Visual Studio Code", Icon: "vscode"},
}

func (s *Service) GetFileOpenerSettings(ctx context.Context) (FileOpenerSettings, error) {
	selected, err := s.Store.GetFileOpener(ctx)
	if err != nil {
		return FileOpenerSettings{}, err
	}
	if _, ok := fileOpenerByID(selected); !ok {
		selected = "system"
	}
	options := make([]FileOpenerOption, len(fileOpenerCatalog))
	copy(options, fileOpenerCatalog)
	options[0].Available = systemFileOpenerAvailable(s.fileOpenerOS())
	available := s.fileOpenerAvailable
	if available == nil {
		available = defaultFileOpenerAvailable
	}
	if s.fileOpenerOS() == "darwin" {
		options[1].Available = available(ctx, "Cursor")
		options[2].Available = available(ctx, "Visual Studio Code")
	}
	return FileOpenerSettings{Selected: selected, Options: options}, nil
}

func (s *Service) SaveFileOpenerSettings(ctx context.Context, appID string) (FileOpenerSettings, error) {
	appID = strings.TrimSpace(strings.ToLower(appID))
	if _, ok := fileOpenerByID(appID); !ok {
		return FileOpenerSettings{}, fmt.Errorf("不支持的文件打开应用")
	}
	if err := s.Store.SaveFileOpener(ctx, appID); err != nil {
		return FileOpenerSettings{}, err
	}
	return s.GetFileOpenerSettings(ctx)
}

// OpenLocalFile 只接受已存在的绝对路径，并通过固定应用白名单打开。
func (s *Service) OpenLocalFile(ctx context.Context, req LocalFileOpenRequest) error {
	filePath := filepath.Clean(strings.TrimSpace(req.Path))
	if filePath == "." || !filepath.IsAbs(filePath) {
		return fmt.Errorf("文件路径必须是绝对路径")
	}
	if _, err := os.Stat(filePath); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("文件不存在")
		}
		return fmt.Errorf("读取文件: %w", err)
	}
	appID, err := s.Store.GetFileOpener(ctx)
	if err != nil {
		return err
	}
	option, ok := fileOpenerByID(appID)
	if !ok {
		return fmt.Errorf("文件打开应用配置无效")
	}
	command, args, err := buildFileOpenCommand(s.fileOpenerOS(), option.ID, option.Name, filePath)
	if err != nil {
		return err
	}
	run := s.fileOpenerRun
	if run == nil {
		run = func(ctx context.Context, name string, args ...string) error {
			return exec.CommandContext(ctx, name, args...).Run()
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := run(cctx, command, args...); err != nil {
		return fmt.Errorf("打开文件失败: %w", err)
	}
	return nil
}

func (s *Service) fileOpenerOS() string {
	if s.fileOpenerGOOS != "" {
		return s.fileOpenerGOOS
	}
	return runtime.GOOS
}

func fileOpenerByID(id string) (FileOpenerOption, bool) {
	for _, option := range fileOpenerCatalog {
		if option.ID == id {
			return option, true
		}
	}
	return FileOpenerOption{}, false
}

func defaultFileOpenerAvailable(ctx context.Context, appName string) bool {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return exec.CommandContext(cctx, "open", "-Ra", appName).Run() == nil
}

func systemFileOpenerAvailable(goos string) bool {
	switch goos {
	case "darwin", "windows":
		return true
	case "linux":
		_, err := exec.LookPath("xdg-open")
		return err == nil
	default:
		return false
	}
}

func buildFileOpenCommand(goos, appID, appName, filePath string) (string, []string, error) {
	switch goos {
	case "darwin":
		if appID == "system" {
			return "open", []string{filePath}, nil
		}
		return "open", []string{"-a", appName, filePath}, nil
	case "linux":
		if appID == "system" {
			return "xdg-open", []string{filePath}, nil
		}
	case "windows":
		if appID == "system" {
			return "rundll32", []string{"url.dll,FileProtocolHandler", filePath}, nil
		}
	}
	return "", nil, fmt.Errorf("当前系统不支持所选文件打开应用")
}
