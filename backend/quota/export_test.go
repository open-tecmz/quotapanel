package quota

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"quotapanel/backend/base/db"
)

// openTestQuotaDB 额外开一个独立的临时数据库，用于跨库往返测试。
func openTestQuotaDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "database.db")
	g, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	if err := g.AutoMigrate(&Account{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	return g
}

func TestExportAccountsWithoutKeys(t *testing.T) {
	setupQuotaDB(t)
	svc := NewService()
	if _, err := svc.AddAccount("deepseek", "Main", "sk-main-key", "first note"); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if _, err := svc.AddAccount("deepseek", "", "sk-second-key", ""); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if _, err := svc.AddAccount("claude-web", "Web", "", ""); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	data, err := svc.ExportAccounts(false)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	var doc exportFile
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("экспорт не является корректным JSON: %v", err)
	}
	if doc.Version != exportFileVersion {
		t.Errorf("version = %d, ожидали %d", doc.Version, exportFileVersion)
	}
	if doc.IncludesKeys {
		t.Error("includesKeys должен быть false при экспорте без ключей")
	}
	if len(doc.Accounts) != 3 {
		t.Fatalf("accounts = %d, ожидали 3", len(doc.Accounts))
	}
	for i, acc := range doc.Accounts {
		if acc.Key != "" {
			t.Errorf("accounts[%d].key = %q, ожидали пусто", i, acc.Key)
		}
	}
	if doc.Accounts[0].Provider != "deepseek" || doc.Accounts[0].Name != "Main" || doc.Accounts[0].Note != "first note" {
		t.Errorf("accounts[0] = %+v", doc.Accounts[0])
	}
	if doc.Accounts[1].Name != "" {
		t.Errorf("accounts[1].name = %q, ожидали пустое (сохранённое) имя", doc.Accounts[1].Name)
	}
	if doc.Accounts[2].Provider != "claude-web" || doc.Accounts[2].Name != "Web" {
		t.Errorf("accounts[2] = %+v", doc.Accounts[2])
	}
	if strings.Contains(string(data), "sk-main-key") || strings.Contains(string(data), "sk-second-key") {
		t.Error("файл экспорта без ключей не должен содержать ключи")
	}
}

func TestExportAccountsWithKeys(t *testing.T) {
	setupQuotaDB(t)
	svc := NewService()
	if _, err := svc.AddAccount("deepseek", "Main", "sk-main-key", ""); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if _, err := svc.AddAccount("claude-web", "Web", "", ""); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	data, err := svc.ExportAccounts(true)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	var doc exportFile
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("экспорт не является корректным JSON: %v", err)
	}
	if !doc.IncludesKeys {
		t.Error("includesKeys должен быть true при экспорте с ключами")
	}
	if len(doc.Accounts) != 2 {
		t.Fatalf("accounts = %d, ожидали 2", len(doc.Accounts))
	}
	if doc.Accounts[0].Key != "sk-main-key" {
		t.Errorf("accounts[0].key = %q, ожидали sk-main-key", doc.Accounts[0].Key)
	}
	if doc.Accounts[1].Key != "" {
		t.Errorf("accounts[1].key = %q, ожидали пусто", doc.Accounts[1].Key)
	}
}

func TestImportAccountsSkipsDuplicatesAndUnknownProviders(t *testing.T) {
	setupQuotaDB(t)
	svc := NewService()
	if _, err := svc.AddAccount("deepseek", "Existing", "sk-existing", ""); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	file := `{
  "version": 1,
  "exportedAt": "2026-12-25T00:00:00Z",
  "includesKeys": true,
  "accounts": [
    {"provider": "deepseek", "name": "Dup existing", "key": "sk-existing"},
    {"provider": "deepseek", "name": "New A", "key": "sk-new-a"},
    {"provider": "unknown-provider", "name": "Mystery", "key": "sk-x"},
    {"provider": "claude-web", "name": "Web", "note": "browser"},
    {"provider": "claude-web", "name": "Web"},
    {"provider": "deepseek", "name": "New A again", "key": "sk-new-a"},
    {"provider": "deepseek", "name": "New B", "key": "sk-new-b"}
  ]
}`
	res, err := svc.ImportAccounts([]byte(file))
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if res.Imported != 3 || res.SkippedDuplicates != 3 || res.SkippedUnknownProviders != 1 {
		t.Fatalf("result = %+v, ожидали imported=3, dups=3, unknown=1", res)
	}

	list, err := svc.ListAccounts()
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	wantNames := []string{"Existing", "New A", "Web", "New B"}
	if len(list) != len(wantNames) {
		t.Fatalf("аккаунтов %d, ожидали %d", len(list), len(wantNames))
	}
	for i, want := range wantNames {
		if list[i].Name != want {
			t.Errorf("list[%d].Name = %q, ожидали %q", i, list[i].Name, want)
		}
		if list[i].SortOrder != i+1 {
			t.Errorf("list[%d].SortOrder = %d, ожидали %d", i, list[i].SortOrder, i+1)
		}
	}
	if list[2].Note != "browser" {
		t.Errorf("note импортированного веб-аккаунта = %q", list[2].Note)
	}
}

func TestImportAccountsKeylessDuplicateAgainstExisting(t *testing.T) {
	setupQuotaDB(t)
	svc := NewService()
	if _, err := svc.AddAccount("claude-web", "Web", "", ""); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	file := `{"version":1,"accounts":[{"provider":"claude-web","name":"Web"},{"provider":"claude-web","name":"Other"}]}`
	res, err := svc.ImportAccounts([]byte(file))
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if res.Imported != 1 || res.SkippedDuplicates != 1 {
		t.Fatalf("result = %+v, ожидали imported=1, dups=1", res)
	}
}

func TestImportAccountsRoundTrip(t *testing.T) {
	setupQuotaDB(t)
	svc := NewService()
	if _, err := svc.AddAccount("deepseek", "Main", "sk-one", "first"); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if _, err := svc.AddAccount("custom", "Thief", `{"url":"https://example.com","auth":"none"}`, "second"); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if _, err := svc.AddAccount("claude-web", "Web", "", "browser"); err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	before, err := svc.ListAccounts()
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	data, err := svc.ExportAccounts(true)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	db.SetDB(openTestQuotaDB(t))
	res, err := svc.ImportAccounts(data)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if res.Imported != len(before) || res.SkippedDuplicates != 0 || res.SkippedUnknownProviders != 0 {
		t.Fatalf("result = %+v, ожидали imported=%d", res, len(before))
	}
	after, err := svc.ListAccounts()
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("аккаунтов %d, ожидали %d", len(after), len(before))
	}
	for i := range before {
		b, a := before[i], after[i]
		if a.Provider != b.Provider || a.Name != b.Name || a.Note != b.Note || a.Key != b.Key || a.SortOrder != b.SortOrder {
			t.Errorf("аккаунт %d не совпал: было %+v, стало %+v", i, b, a)
		}
	}

	// Повторный импорт того же файла ничего не добавляет и не перезаписывает.
	res2, err := svc.ImportAccounts(data)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if res2.Imported != 0 || res2.SkippedDuplicates != len(before) {
		t.Fatalf("повторный импорт: %+v, ожидали imported=0, dups=%d", res2, len(before))
	}
}

func TestImportAccountsKeylessSkippedByAutoQuery(t *testing.T) {
	setupQuotaDB(t)
	svc := NewService()
	file := `{"version":1,"accounts":[{"provider":"deepseek","name":"No Key"},{"provider":"claude-web","name":"Web"}]}`
	res, err := svc.ImportAccounts([]byte(file))
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if res.Imported != 2 {
		t.Fatalf("imported = %d, ожидали 2", res.Imported)
	}
	var rows []Account
	if err := db.DB().Order("sort_order asc").Find(&rows).Error; err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("строк %d, ожидали 2", len(rows))
	}
	if rows[0].Key != "" || rows[1].Key != "" {
		t.Fatalf("у импортированных без ключей аккаунтов key должен быть пуст: %+v", rows)
	}
	s := NewService()
	s.SetBrowserRunner(sessionBrowser{hasSession: true})
	if s.canAutoQuery(&rows[0]) {
		t.Error("API-аккаунт без ключа не должен участвовать в автоопросе")
	}
	if s.canAutoQuery(&Account{ID: 99, Provider: "antigravity", Key: ""}) == false {
		t.Error("провайдер с необязательным ключом должен опрашиваться и без ключа")
	}
	if !s.canAutoQuery(&Account{ID: 100, Provider: "deepseek", Key: "sk-some"}) {
		t.Error("API-аккаунт с ключом должен участвовать в автоопросе")
	}
}

func TestImportAccountsErrors(t *testing.T) {
	setupQuotaDB(t)
	svc := NewService()
	cases := []struct {
		name string
		data []byte
	}{
		{"не JSON", []byte("not json")},
		{"неподдерживаемая версия", []byte(`{"version":2,"accounts":[]}`)},
		{"слишком большой файл", bytes.Repeat([]byte(" "), MaxImportSize+1)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := svc.ImportAccounts(c.data); err == nil {
				t.Fatalf("ожидали ошибку для случая %q", c.name)
			}
		})
	}

	res, err := svc.ImportAccounts([]byte(`{"version":1,"accounts":[]}`))
	if err != nil {
		t.Fatalf("пустой список аккаунтов должен импортироваться без ошибки: %v", err)
	}
	if res.Imported != 0 {
		t.Errorf("imported = %d, ожидали 0", res.Imported)
	}
}
