package main

import (
	"fmt"
	"path/filepath"

	"quotapanel/backend/quota"
)

// quotaAlertParams 是前端保存 / 测试额度提醒时传入的表单。
type quotaAlertParams struct {
	Enabled     bool   `json:"enabled"`
	URL         string `json:"url"`
	Threshold   string `json:"threshold"`
	ContentType string `json:"contentType"`
	Body        string `json:"body"`
}

func (p quotaAlertParams) options() quota.AlertOptions {
	return quota.NormalizeAlertOptions(quota.AlertOptions{
		Enabled:      p.Enabled,
		URL:          p.URL,
		Threshold:    p.Threshold,
		ContentType:  p.ContentType,
		BodyTemplate: p.Body,
	})
}

// quotaAlertOptions 返回归一化后的当前配置（缺字段按默认值处理）。
func (a *App) quotaAlertOptions() quota.AlertOptions {
	return quota.AlertOptions{
		Enabled:      a.config.QuotaAlertEnabled,
		URL:          a.config.QuotaAlertURL,
		Threshold:    a.config.QuotaAlertThreshold,
		ContentType:  a.config.QuotaAlertContentType,
		BodyTemplate: a.config.QuotaAlertBody,
	}
}

// quotaAlertPayload 供设置页回显，字段与 AlertOptions 的 JSON tag 一致。
// 没有 URL 时视为关闭，避免界面显示「已开启」却永远不会发送。
func (a *App) quotaAlertPayload() quota.AlertOptions {
	opts := quota.NormalizeAlertOptions(a.quotaAlertOptions())
	if opts.URL == "" {
		opts.Enabled = false
	}
	return opts
}

// applyQuotaAlert 归一化并持久化额度提醒配置。
// URL 只在开关打开时校验：关闭状态下允许保留旧的非法地址（或留空），
// 否则用户想关掉提醒时会被历史地址拦住，配置无法保存。
func (a *App) applyQuotaAlert(p quotaAlertParams) error {
	opts := p.options()
	if opts.Enabled {
		if opts.URL == "" {
			return fmt.Errorf("%s", quota.T("error.quota.alert.url-required"))
		}
		if err := quota.ValidateWebhookURL(opts.URL); err != nil {
			return err
		}
	}
	a.config.QuotaAlertEnabled = opts.Enabled
	a.config.QuotaAlertURL = opts.URL
	a.config.QuotaAlertThreshold = opts.Threshold
	a.config.QuotaAlertContentType = opts.ContentType
	a.config.QuotaAlertBody = opts.BodyTemplate
	return a.store.Save(a.config)
}

// ensureQuotaAlerter 返回绑定数据目录的状态提醒器（启动时已创建）。
func (a *App) ensureQuotaAlerter() *quota.Alerter {
	if a.quotaAlerter == nil {
		a.quotaAlerter = quota.NewAlerter(filepath.Join(a.dataDir, "quota-alert-state.json"))
	}
	return a.quotaAlerter
}

// testQuotaAlert 发送一条测试 payload，不读取也不写入基线。
func (a *App) testQuotaAlert(p quotaAlertParams) error {
	return a.ensureQuotaAlerter().SendTest(p.options())
}

// notifyQuotaAlerts 在额度结果发布后检查状态跃迁，异步发送 Webhook。
// 失败只记日志，绝不影响额度查询结果；整条路径有 panic 兜底。
func (a *App) notifyQuotaAlerts(snaps []*quota.Snapshot) {
	defer a.guardPanic("notifyQuotaAlerts")
	opts := a.quotaAlertPayload()
	if !opts.Enabled || opts.URL == "" {
		return
	}
	a.ensureQuotaAlerter().Notify(opts, snaps)
}
