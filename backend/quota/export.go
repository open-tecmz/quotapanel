package quota

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"quotapanel/backend/base/db"

	"gorm.io/gorm"
)

// 账号导出文件的格式版本；结构不兼容变化时递增。
const exportFileVersion = 1

// MaxImportSize 是导入文件允许的最大字节数。
const MaxImportSize = 1 << 20

// exportFile 是导出文件的顶层结构（扁平 JSON，camelCase 与前端接口一致）。
type exportFile struct {
	Version      int             `json:"version"`
	ExportedAt   time.Time       `json:"exportedAt"`
	IncludesKeys bool            `json:"includesKeys"`
	Accounts     []exportAccount `json:"accounts"`
}

// exportAccount 是导出文件中的一条账号元数据；不含 Key 时 key 字段省略。
type exportAccount struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	Note     string `json:"note,omitempty"`
	Key      string `json:"key,omitempty"`
}

// ImportResult 是导入结果汇总（供前端提示）。
type ImportResult struct {
	Cancelled               bool `json:"cancelled,omitempty"`
	Imported                int  `json:"imported"`
	SkippedDuplicates       int  `json:"skippedDuplicates"`
	SkippedUnknownProviders int  `json:"skippedUnknownProviders"`
}

// ExportAccounts 生成账号导出文件内容。
// includeKeys=false 时不写入任何 Key（默认行为，文件可安全保存/传递）；
// includeKeys=true 时原样写入 Key，调用方须向用户明确告警。
func (s *Service) ExportAccounts(includeKeys bool) ([]byte, error) {
	g := db.DB()
	if g == nil {
		return nil, fmt.Errorf("%s", T("error.service.database-unavailable"))
	}
	var accounts []Account
	if err := g.Order("sort_order asc, id asc").Find(&accounts).Error; err != nil {
		return nil, err
	}
	doc := exportFile{
		Version:      exportFileVersion,
		ExportedAt:   now().UTC(),
		IncludesKeys: includeKeys,
		Accounts:     make([]exportAccount, 0, len(accounts)),
	}
	for i := range accounts {
		item := exportAccount{Provider: accounts[i].Provider, Name: accounts[i].Name, Note: accounts[i].Note}
		if includeKeys {
			item.Key = accounts[i].Key
		}
		doc.Accounts = append(doc.Accounts, item)
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// ImportAccounts 从导出 JSON 导入账号。
// 未知供应商和重复账号会被跳过（不覆盖已有数据）；新账号按文件中的顺序追加到末尾。
// 没有 Key 的条目也会导入（例如导出了不含 Key 的文件），之后可在编辑界面补填。
func (s *Service) ImportAccounts(data []byte) (*ImportResult, error) {
	if len(data) > MaxImportSize {
		return nil, fmt.Errorf("%s", T("error.service.import-too-large"))
	}
	var doc exportFile
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s", T("error.service.import-invalid-json"))
	}
	if doc.Version != exportFileVersion {
		return nil, fmt.Errorf(T("error.service.import-unsupported-version"), doc.Version)
	}
	g := db.DB()
	if g == nil {
		return nil, fmt.Errorf("%s", T("error.service.database-unavailable"))
	}
	result := &ImportResult{}
	err := g.Transaction(func(tx *gorm.DB) error {
		var existing []Account
		if err := tx.Find(&existing).Error; err != nil {
			return err
		}
		seenKeys := make(map[string]struct{}, len(existing))
		seenNames := make(map[string]struct{}, len(existing))
		maxOrder := 0
		for i := range existing {
			acc := &existing[i]
			if acc.SortOrder > maxOrder {
				maxOrder = acc.SortOrder
			}
			if acc.Key != "" {
				seenKeys[importDedupKey(acc.Provider, acc.Key)] = struct{}{}
			}
			seenNames[importDedupKey(acc.Provider, acc.Name)] = struct{}{}
		}
		for i := range doc.Accounts {
			item := doc.Accounts[i]
			provider := strings.TrimSpace(item.Provider)
			if _, ok := GetProvider(provider); !ok {
				result.SkippedUnknownProviders++
				continue
			}
			key := strings.TrimSpace(item.Key)
			name := strings.TrimSpace(item.Name)
			// 有 Key 的按 provider+key 查重（与新增账号的查重口径一致）；
			// 没有 Key 的（含网页登录类）按 provider+name 查重。
			if key != "" {
				if _, dup := seenKeys[importDedupKey(provider, key)]; dup {
					result.SkippedDuplicates++
					continue
				}
			} else if _, dup := seenNames[importDedupKey(provider, name)]; dup {
				result.SkippedDuplicates++
				continue
			}
			acc := &Account{
				Provider:  provider,
				Name:      name,
				Key:       key,
				Note:      strings.TrimSpace(item.Note),
				SortOrder: maxOrder + result.Imported + 1,
			}
			if err := tx.Create(acc).Error; err != nil {
				return err
			}
			result.Imported++
			if key != "" {
				seenKeys[importDedupKey(provider, key)] = struct{}{}
			}
			seenNames[importDedupKey(provider, name)] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// importDedupKey 拼出查重用的复合键（\x00 不会出现在 Provider/Name/Key 里）。
func importDedupKey(provider, value string) string {
	return provider + "\x00" + value
}
