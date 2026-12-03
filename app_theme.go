package main

import "strings"

// themeKind 归一化配置里保存的主题值。
// 只保留 "light" / "dark"，其余（含空字符串 = 用户还没选过）统一返回空，
// 由前端在空值时跟随系统深浅色。
func themeKind(theme string) string {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "dark":
		return "dark"
	case "light":
		return "light"
	}
	return ""
}

// themeCall 处理主题读写：setting.getTheme / setting.setTheme。
func (a *App) themeCall(name string, decode func(interface{}) error) (interface{}, error) {
	if name == "setting.getTheme" {
		return themeKind(a.config.Theme), nil
	}

	var p struct {
		Theme string `json:"theme"`
	}
	if err := decode(&p); err != nil {
		return nil, err
	}
	a.config.Theme = themeKind(p.Theme)
	return nil, a.store.Save(a.config)
}
