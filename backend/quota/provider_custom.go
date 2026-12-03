package quota

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Custom API — универсальный провайдер для произвольных REST-эндпоинтов с JSON-ответом.
// Конфигурация (URL, авторизация, JSON-пути к значениям) приходит в поле Key аккаунта
// в виде JSON-документа; его собирает форма в QuotaAccountModal, поэтому пересборка
// приложения для нового поставщика квот не нужна.
//
// Схема конфигурации (camelCase, все пути — точечная нотация с индексами вида items[0].total):
//
//	{
//	  "url": "https://api.example.com/v1/credits",   // обязательный
//	  "method": "GET",                               // GET (по умолчанию) | POST
//	  "auth": "bearer",                              // bearer | token | query | none
//	  "token": "sk-...",                             // токен (кроме auth=none)
//	  "query_key": "key",                            // имя query-параметра для auth=query
//	  "headers": {"X-Team": "team-a"},               // дополнительные заголовки
//	  "currency": "$",                               // символ для format=money
//	  "unit_divisor": 500000,                        // делитель числовых значений
//	  "plan": "Pro",                                 // подпись плана (опционально)
//	  "balances": [ {"label": "Доступный баланс", "path": "data.total_credits",
//	                 "subtract_path": "data.total_usage", "format": "money"} ],
//	  "stats":    [ {"label": "Запросов", "path": "data.request_count", "format": "int"} ],
//	  "windows":  [ {"label": "5 ч", "used_path": "data.five.used",
//	                 "limit_path": "data.five.limit", "reset_path": "data.five.reset_at"} ]
//	}
func init() { Register(customProvider{}) }

type customProvider struct{}

func (customProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "custom",
		Name:        "Custom API",
		Description: T("provider.custom.description"),
		Mode:        ModeAPI,
		KeyLabel:    T("provider.custom.keyLabel"),
		KeyHint:     T("provider.custom.keyHint"),
	}
}

// customEntry — одна строка balances/stats: путь к значению и опционально вычитаемое.
type customEntry struct {
	Label        string `json:"label"`
	Path         string `json:"path"`
	SubtractPath string `json:"subtract_path"`
	Format       string `json:"format"` // money | int | raw
}

// customWindow — строка windows: путь к израсходованному и лимиту окна.
type customWindow struct {
	Label     string `json:"label"`
	UsedPath  string `json:"used_path"`
	LimitPath string `json:"limit_path"`
	ResetPath string `json:"reset_path"`
}

// customConfig — разобранный JSON из поля Key аккаунта.
type customConfig struct {
	URL         string            `json:"url"`
	Method      string            `json:"method"`
	Auth        string            `json:"auth"`
	Token       string            `json:"token"`
	QueryKey    string            `json:"query_key"`
	Headers     map[string]string `json:"headers"`
	Currency    string            `json:"currency"`
	UnitDivisor float64           `json:"unit_divisor"`
	Plan        string            `json:"plan"`
	Balances    []customEntry     `json:"balances"`
	Stats       []customEntry     `json:"stats"`
	Windows     []customWindow    `json:"windows"`
}

func parseCustomConfig(raw string) (*customConfig, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("%s", T("error.custom.config-empty"))
	}
	if !strings.HasPrefix(raw, "{") {
		return nil, fmt.Errorf("%s", T("error.custom.config-not-json"))
	}
	var cfg customConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, fmt.Errorf(T("error.custom.config-parse-failed"), err)
	}
	cfg.URL = strings.TrimSpace(cfg.URL)
	if cfg.URL == "" {
		return nil, fmt.Errorf("%s", T("error.custom.need-url"))
	}
	if !strings.HasPrefix(cfg.URL, "http://") && !strings.HasPrefix(cfg.URL, "https://") {
		cfg.URL = "https://" + cfg.URL
	}
	cfg.URL = strings.TrimRight(cfg.URL, "/")
	if cfg.Method == "" {
		cfg.Method = "GET"
	}
	cfg.Method = strings.ToUpper(cfg.Method)
	if cfg.Method != "GET" && cfg.Method != "POST" {
		return nil, fmt.Errorf(T("error.custom.bad-method"), cfg.Method)
	}
	switch cfg.Auth {
	case "":
		cfg.Auth = "bearer"
	case "bearer", "token", "query", "none":
	default:
		return nil, fmt.Errorf(T("error.custom.bad-auth"), cfg.Auth)
	}
	if cfg.Auth != "none" && strings.TrimSpace(cfg.Token) == "" {
		return nil, fmt.Errorf("%s", T("error.custom.need-token"))
	}
	if cfg.Auth == "query" && strings.TrimSpace(cfg.QueryKey) == "" {
		cfg.QueryKey = "key"
	}
	if cfg.UnitDivisor <= 0 {
		cfg.UnitDivisor = 1
	}
	if strings.TrimSpace(cfg.Currency) == "" {
		cfg.Currency = "$"
	}
	return &cfg, nil
}

// resolveJSONPath возвращает значение по пути вида data.items[0].total.
// Поддерживаются объекты (map) и массивы ([]interface{}); корневой путь "" не допускается.
func resolveJSONPath(root interface{}, path string) (interface{}, bool) {
	cur := root
	for _, seg := range strings.Split(strings.TrimSpace(path), ".") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			return nil, false
		}
		name, index, hasIndex := splitIndexSegment(seg)
		if name != "" {
			m, ok := cur.(map[string]interface{})
			if !ok {
				return nil, false
			}
			cur, ok = m[name]
			if !ok {
				return nil, false
			}
		}
		if hasIndex {
			list, ok := cur.([]interface{})
			if !ok || index < 0 || index >= len(list) {
				return nil, false
			}
			cur = list[index]
		}
	}
	return cur, true
}

// splitIndexSegment разбирает сегменты вида "items[0]" / "items" / "[0]".
func splitIndexSegment(seg string) (name string, index int, hasIndex bool) {
	if i := strings.IndexByte(seg, '['); i >= 0 {
		if !strings.HasSuffix(seg, "]") {
			return seg, 0, false
		}
		name = seg[:i]
		n, err := strconv.Atoi(seg[i+1 : len(seg)-1])
		if err != nil {
			return seg, 0, false
		}
		return name, n, true
	}
	return seg, 0, false
}

// customNumber приводит значение из JSON к числу: числа — как есть,
// строки без единиц — через ParseFloat, остальное не парсится.
func customNumber(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case string:
		s := strings.TrimSpace(n)
		if f, err := strconv.ParseFloat(strings.TrimPrefix(strings.TrimPrefix(s, "$"), "€"), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

// formatCustomValue выводит число в выбранном формате.
func formatCustomValue(v float64, format, currency string, divisor float64) string {
	v = v / divisor
	switch format {
	case "money":
		return fmt.Sprintf("%s%.2f", currency, v)
	case "int":
		return strconv.FormatFloat(v, 'f', 0, 64)
	default:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
}

// customRawString выводит непarsed-значение (даты, текстовые статусы) как строку.
func customRawString(v interface{}) (string, bool) {
	switch s := v.(type) {
	case string:
		return strings.TrimSpace(s), true
	case float64:
		return strconv.FormatFloat(s, 'f', -1, 64), true
	}
	return "", false
}

func (customProvider) Query(qc *QueryContext) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, fmt.Errorf("%s", T("error.missing-account-information"))
	}
	return queryCustom(qc, qc.Account.Key)
}

// queryCustom вынесена с отдельным полем key, чтобы тесты подменяли адрес.
func queryCustom(qc *QueryContext, rawKey string) (*Snapshot, error) {
	cfg, err := parseCustomConfig(rawKey)
	if err != nil {
		return nil, err
	}

	target := cfg.URL
	headers := map[string]string{"Accept": "application/json", "User-Agent": "QuotaPanel-Quota/1.0"}
	for k, v := range cfg.Headers {
		if k = strings.TrimSpace(k); k != "" {
			headers[k] = v
		}
	}
	switch cfg.Auth {
	case "bearer":
		headers["Authorization"] = "Bearer " + cfg.Token
	case "token":
		headers["Authorization"] = cfg.Token
	case "query":
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target = target + sep + url.QueryEscape(cfg.QueryKey) + "=" + url.QueryEscape(cfg.Token)
	}

	var payload interface{}
	if cfg.Method == "POST" {
		if err := httpPostJSON(target, headers, nil, &payload); err != nil {
			return nil, redactRequestError(err, target)
		}
	} else {
		if err := httpGetJSON(target, headers, &payload); err != nil {
			return nil, redactRequestError(err, target)
		}
	}

	snap := &Snapshot{
		Provider:  "custom",
		Plan:      Lit(strings.TrimSpace(cfg.Plan)),
		Status:    "ok",
		Windows:   []Window{},
		Balances:  []Stat{},
		Stats:     []Stat{},
		UpdatedAt: now(),
	}

	for _, entry := range cfg.Balances {
		v, ok := resolveJSONPath(payload, entry.Path)
		if !ok {
			return nil, fmt.Errorf(T("error.custom.path-not-found-balance"), entry.Path, entry.Label)
		}
		num, ok := customNumber(v)
		if !ok {
			return nil, fmt.Errorf(T("error.custom.path-not-number-balance"), entry.Path, entry.Label)
		}
		if entry.SubtractPath != "" {
			sub, ok := resolveJSONPath(payload, entry.SubtractPath)
			if !ok {
				return nil, fmt.Errorf(T("error.custom.path-not-found-balance"), entry.SubtractPath, entry.Label)
			}
			subN, ok := customNumber(sub)
			if !ok {
				return nil, fmt.Errorf(T("error.custom.path-not-number-balance"), entry.SubtractPath, entry.Label)
			}
			num -= subN
		}
		snap.Balances = append(snap.Balances, Stat{
			Label: Lit(strings.TrimSpace(entry.Label)),
			Value: Lit(formatCustomValue(num, entry.Format, cfg.Currency, cfg.UnitDivisor)),
		})
	}

	for _, entry := range cfg.Stats {
		v, ok := resolveJSONPath(payload, entry.Path)
		if !ok {
			return nil, fmt.Errorf(T("error.custom.path-not-found-stats"), entry.Path, entry.Label)
		}
		if num, isNum := customNumber(v); isNum {
			snap.Stats = append(snap.Stats, Stat{
				Label: Lit(strings.TrimSpace(entry.Label)),
				Value: Lit(formatCustomValue(num, entry.Format, cfg.Currency, cfg.UnitDivisor)),
			})
			continue
		}
		raw, ok := customRawString(v)
		if !ok {
			return nil, fmt.Errorf(T("error.custom.bad-value-type-stats"), entry.Path, entry.Label)
		}
		snap.Stats = append(snap.Stats, Stat{Label: Lit(strings.TrimSpace(entry.Label)), Value: Lit(raw)})
	}

	maxPercent := 0.0
	for i, w := range cfg.Windows {
		usedV, ok := resolveJSONPath(payload, w.UsedPath)
		if !ok {
			return nil, fmt.Errorf(T("error.custom.path-not-found-window"), w.UsedPath, w.Label)
		}
		limitV, ok := resolveJSONPath(payload, w.LimitPath)
		if !ok {
			return nil, fmt.Errorf(T("error.custom.path-not-found-window"), w.LimitPath, w.Label)
		}
		used, ok := customNumber(usedV)
		if !ok {
			return nil, fmt.Errorf(T("error.custom.path-not-number-window"), w.UsedPath, w.Label)
		}
		limit, ok := customNumber(limitV)
		if !ok {
			return nil, fmt.Errorf(T("error.custom.path-not-number-window"), w.LimitPath, w.Label)
		}
		win := Window{
			Key:    fmt.Sprintf("custom-%d", i+1),
			Label:  Lit(strings.TrimSpace(w.Label)),
			Status: "ok",
		}
		if limit > 0 {
			win.Percent = used / limit * 100
			win.Status = normalizeStatus("", win.Percent)
			win.Detail = Lit(fmt.Sprintf("%s / %s",
				formatCustomValue(used, "money", cfg.Currency, cfg.UnitDivisor),
				formatCustomValue(limit, "money", cfg.Currency, cfg.UnitDivisor)))
		}
		if win.Percent > maxPercent {
			maxPercent = win.Percent
		}
		if w.ResetPath != "" {
			if v, ok := resolveJSONPath(payload, w.ResetPath); ok {
				if s, ok := customRawString(v); ok {
					win.ResetAt = s
				}
			}
		}
		snap.Windows = append(snap.Windows, win)
	}
	if len(snap.Windows) > 0 {
		snap.Status = normalizeStatus("", maxPercent)
	}
	return snap, nil
}
