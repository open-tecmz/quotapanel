package main

import (
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"quotapanel/backend/base/platform"
	"quotapanel/backend/quota"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// decodePNGBase64 校验并解码前端 Canvas 导出的 PNG。
func decodePNGBase64(value string) ([]byte, error) {
	if len(value) > 14<<20 {
		return nil, fmt.Errorf("%s", quota.T("error.app.quota.image-too-large"))
	}
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf(quota.T("error.app.quota.invalid-image-data"), err)
	}
	if len(data) < 8 || string(data[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil, fmt.Errorf("%s", quota.T("error.app.quota.only-png-images-supported"))
	}
	return data, nil
}

// quotaCall 处理 quota.* 命名空间的所有 Call 请求。
// 由 app_call.go 的 Call 方法路由过来。
func (a *App) quotaCall(name string, decode func(interface{}) error) (interface{}, error) {
	switch name {

	case "quota.getProviders":
		return a.quotaSvc.ListProviders(), nil

	case "quota.getAccounts":
		return a.quotaSvc.ListAccounts()

	case "quota.getSnapshots":
		// 返回内存中已缓存的额度结果，只读、不触发供应商查询。
		return a.quotaSnapshotList(), nil

	case "quota.addAccount":
		var p struct {
			Provider string `json:"provider"`
			Name     string `json:"name"`
			Key      string `json:"key"`
			Note     string `json:"note"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		return a.quotaSvc.AddAccount(p.Provider, p.Name, p.Key, p.Note)

	case "quota.updateAccount":
		var p struct {
			ID   uint   `json:"id"`
			Name string `json:"name"`
			Key  string `json:"key"`
			Note string `json:"note"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		return a.quotaSvc.UpdateAccount(p.ID, p.Name, p.Key, p.Note)

	case "quota.reorderAccounts":
		var p struct {
			IDs []uint `json:"ids"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		return nil, a.quotaSvc.ReorderAccounts(p.IDs)

	case "quota.deleteAccount":
		var p struct {
			ID uint `json:"id"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		return nil, a.quotaSvc.DeleteAccount(p.ID)

	case "quota.exportAccounts":
		var p struct {
			IncludeKeys bool `json:"includeKeys"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		data, err := a.quotaSvc.ExportAccounts(p.IncludeKeys)
		if err != nil {
			return nil, err
		}
		filename := fmt.Sprintf("quotapanel-accounts-%s.json", time.Now().Format("20060102-150405"))
		path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
			Title:           quota.T("app.quota.export-accounts"),
			DefaultFilename: filename,
			Filters:         []runtime.FileFilter{{DisplayName: quota.T("app.quota.json-file"), Pattern: "*.json"}},
		})
		if err != nil {
			return nil, err
		}
		if path == "" {
			return false, nil
		}
		// 文件中可能包含密钥（勾选 includeKeys 时），权限只开给当前用户。
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return nil, fmt.Errorf(quota.T("error.app.quota.export-write-failed"), err)
		}
		return true, nil

	case "quota.importAccounts":
		path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
			Title:   quota.T("app.quota.import-accounts"),
			Filters: []runtime.FileFilter{{DisplayName: quota.T("app.quota.json-file"), Pattern: "*.json"}},
		})
		if err != nil {
			return nil, err
		}
		if path == "" {
			return quota.ImportResult{Cancelled: true}, nil
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf(quota.T("error.app.quota.import-read-failed"), err)
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, quota.MaxImportSize+1))
		if err != nil {
			return nil, fmt.Errorf(quota.T("error.app.quota.import-read-failed"), err)
		}
		return a.quotaSvc.ImportAccounts(data)

	case "quota.queryAccount":
		var p struct {
			ID uint `json:"id"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		return a.queryAccountNow(p.ID)

	case "quota.getHistory":
		return a.getQuotaHistory(decode)

	case "quota.testCustom":
		var p struct {
			Key string `json:"key"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		return a.quotaSvc.TestCustom(p.Key)

	case "quota.queryAll":
		return a.queryAllNow()

	case "quota.beginLogin":
		var p struct {
			ID uint `json:"id"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		return nil, a.quotaSvc.BeginLogin(p.ID)

	case "quota.completeLogin":
		var p struct {
			ID uint `json:"id"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		// 与全量查询共用同一把锁，避免登录完成后立刻查询时和定时轮询叠在一起。
		snap, err := a.completeLoginNow(p.ID)
		if err != nil {
			return nil, err
		}
		a.storeQuotaSnapshot(snap)
		platform.ReloadMiniPanel(a.buildMiniPanelHTML())
		a.notifyQuotaAlerts([]*quota.Snapshot{snap})
		a.recordQuotaHistory([]*quota.Snapshot{snap})
		return snap, nil

	case "quota.saveScreenshot":
		var p struct {
			AccountID uint   `json:"accountId"`
			PNGBase64 string `json:"pngBase64"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		data, err := decodePNGBase64(p.PNGBase64)
		if err != nil {
			return nil, err
		}
		filename := fmt.Sprintf("quota-card-%d.png", p.AccountID)
		path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{Title: quota.T("app.quota.save-card-image"), DefaultFilename: filename, Filters: []runtime.FileFilter{{DisplayName: quota.T("app.quota.png-image"), Pattern: "*.png"}}})
		if err != nil {
			return nil, err
		}
		if path == "" {
			return false, nil
		}
		return true, os.WriteFile(path, data, 0644)

	case "quota.saveImage":
		var p struct {
			Title       string `json:"title"`
			DefaultName string `json:"defaultName"`
			PNGBase64   string `json:"pngBase64"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		data, err := decodePNGBase64(p.PNGBase64)
		if err != nil {
			return nil, err
		}
		title := strings.TrimSpace(p.Title)
		if title == "" {
			title = quota.T("app.quota.save-image")
		}
		filename := filepath.Base(strings.TrimSpace(p.DefaultName))
		if filename == "" || filename == "." || filename == string(filepath.Separator) {
			filename = "quotapanel.png"
		}
		if !strings.HasSuffix(strings.ToLower(filename), ".png") {
			filename += ".png"
		}
		path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{Title: title, DefaultFilename: filename, Filters: []runtime.FileFilter{{DisplayName: quota.T("app.quota.png-image"), Pattern: "*.png"}}})
		if err != nil {
			return nil, err
		}
		if path == "" {
			return false, nil
		}
		return true, os.WriteFile(path, data, 0644)

	default:
		return nil, fmt.Errorf(quota.T("error.unknown-method"), name)
	}
}
