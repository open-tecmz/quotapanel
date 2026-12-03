package main

import (
	"os"

	"quotapanel/backend/base/platform"
	"quotapanel/backend/quota"
)

// settingCall 处理所有 setting.* 路由（应用信息、主题、语言、窗口、系统能力）。
// 返回值：(result, error, matched)，matched=false 表示不是已知的 setting 方法。
func (a *App) settingCall(name string, decode func(interface{}) error) (interface{}, error, bool) {
	switch name {

	case "setting.getAppConfig":
		return a.appConfigPayload(), nil, true

	case "setting.checkVersion":
		result, err := a.checkVersion()
		return result, err, true

	case "setting.getAutoStartEnabled":
		enabled, err := a.autoStartMgr.IsEnabled()
		return enabled, err, true

	case "setting.setAutoStartEnabled":
		var p struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(&p); err != nil {
			return nil, err, true
		}
		if p.Enabled {
			return nil, a.autoStartMgr.Enable(), true
		}
		return nil, a.autoStartMgr.Disable(), true

	case "setting.getApiToken":
		return a.config.ApiToken, nil, true

	case "setting.setApiToken":
		var p struct {
			Token string `json:"token"`
		}
		if err := decode(&p); err != nil {
			return nil, err, true
		}
		a.config.ApiToken = p.Token
		return nil, a.store.Save(a.config), true

	case "setting.getSystemVersion":
		return a.getSystemVersion(), nil, true

	case "setting.getUserInfo":
		return a.getUserInfo(), nil, true

	case "setting.sendAnalytics":
		var p struct {
			Events []AnalyticsEvent `json:"events"`
		}
		if err := decode(&p); err != nil {
			return nil, err, true
		}
		a.sendAnalytics(p.Events)
		return nil, nil, true

	case "setting.getTheme", "setting.setTheme":
		result, err := a.themeCall(name, decode)
		return result, err, true

	case "setting.getLocale":
		return quota.Locale(), nil, true

	case "setting.setLocale":
		var p struct {
			Locale string `json:"locale"`
		}
		if err := decode(&p); err != nil {
			return nil, err, true
		}
		a.config.Locale = p.Locale
		err := a.store.Save(a.config)
		quota.SetLocale(p.Locale)
		a.updateStatusBarMenu()
		// 先用新语言重新推送缓存快照：快照里的标签以词条保存，序列化时才渲染，
		// 所以窗口名、套餐名、明细会立刻切换，不必等供应商重新查询。
		a.republishSnapshots()
		// 再排队做一次全量查询，把错误提示这类查询期文案也换成新语言；
		// 排在当前查询之后执行，避免语言切换恰好撞上轮询时被丢弃。
		// 失败时沿用已有的过期数据保留逻辑，不会清空上次结果。
		go a.refreshQuotasAfterLocaleChange()
		return nil, err, true

	case "setting.showWindow":
		a.showWindow()
		return nil, nil, true

	case "setting.hideWindow":
		a.hideWindow()
		return nil, nil, true

	case "setting.quitApp":
		a.quitApp()
		return nil, nil, true

	case "setting.requestClose":
		a.requestClose()
		return nil, nil, true

	case "setting.restartApp":
		a.restartApp()
		return nil, nil, true

	case "setting.getCloseAction":
		return a.config.CloseAction, nil, true

	case "setting.setCloseAction":
		var p struct {
			Action string `json:"action"`
		}
		if err := decode(&p); err != nil {
			return nil, err, true
		}
		a.config.CloseAction = p.Action
		return nil, a.store.Save(a.config), true

	case "setting.getQuotaAlert":
		return a.quotaAlertPayload(), nil, true

	case "setting.setQuotaAlert":
		var p quotaAlertParams
		if err := decode(&p); err != nil {
			return nil, err, true
		}
		return nil, a.applyQuotaAlert(p), true

	case "setting.testQuotaAlert":
		var p quotaAlertParams
		if err := decode(&p); err != nil {
			return nil, err, true
		}
		return nil, a.testQuotaAlert(p), true

	case "setting.resolveClose":
		var p struct {
			Action   string `json:"action"`
			Remember bool   `json:"remember"`
		}
		if err := decode(&p); err != nil {
			return nil, err, true
		}
		a.resolveClose(p.Action, p.Remember)
		return nil, nil, true

	case "setting.selectDirectory":
		result, err := a.selectDirectory()
		return result, err, true

	case "setting.selectFile":
		result, err := a.selectFile()
		return result, err, true

	case "setting.selectZipFile":
		result, err := a.selectZipFile()
		return result, err, true

	case "setting.saveLogsToFile":
		var p struct {
			ProcessName string `json:"processName"`
			Content     string `json:"content"`
		}
		if err := decode(&p); err != nil {
			return nil, err, true
		}
		return nil, a.saveLogsToFile(p.ProcessName, p.Content), true

	case "setting.getSystemLogs":
		result, err := a.getSystemLogs()
		return result, err, true

	case "setting.getPlatformName":
		return getPlatformName(), nil, true

	case "setting.getPlatformArch":
		return getPlatformArchName(), nil, true

	case "setting.openDataDir":
		return nil, platform.RevealPath(a.dataDir), true

	}
	return nil, nil, false
}

// appConfigPayload 组装前端启动所需的公开配置（不含密钥等敏感项）。
func (a *App) appConfigPayload() map[string]interface{} {
	return map[string]interface{}{
		"name":              appConfig.Name,
		"title":             appConfig.Title,
		"slogan":            appConfig.Slogan,
		"version":           appConfig.Version,
		"website":           appConfig.Website,
		"websiteGithub":     appConfig.WebsiteGithub,
		"websiteGitee":      appConfig.WebsiteGitee,
		"apiBaseUrl":        appConfig.ApiBaseUrl,
		"userBaseUrl":       appConfig.UserBaseUrl,
		"deviceUuid":        a.getDeviceUUID(),
		"analyticsUrl":      appConfig.AnalyticsUrl,
		"versionCheckUrl":   appConfig.VersionCheckUrl,
		"feedbackUrl":       appConfig.FeedbackUrl,
		"guideUrl":          appConfig.GuideUrl,
		"helpUrl":           appConfig.HelpUrl,
		"dataRoot":          a.dataDir,
		"dataRootIsDefault": isDefaultDataDir(a.dataDir),
		"theme":             themeKind(a.config.Theme),
		"updateChannel":     a.configuredUpdateChannel(),
		"skippedVersion":    a.config.SkippedVersion,
		// Enterprise / CI deployments can disable the automatic startup
		// check while keeping the manual check in Settings available.
		"updateCheckDisabled": os.Getenv("QUOTAPANEL_DISABLE_UPDATE_CHECK") == "1",
	}
}
