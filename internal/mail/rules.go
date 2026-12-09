package mail

import (
	"fmt"
	"strings"
	"time"
)

// AutoMoveRuleType 表示自动移动规则的匹配维度。
type AutoMoveRuleType string

const (
	RuleMatchSender  AutoMoveRuleType = "sender"  // 匹配发件人邮箱地址
	RuleMatchSubject AutoMoveRuleType = "subject" // 匹配邮件主题包含指定关键词
)

// AutoMoveRule 描述一条按发件人或主题关键词自动分类并云端移动邮件的规则。
type AutoMoveRule struct {
	ID               string           `json:"id"`
	AccountID        string           `json:"accountId"`
	Name             string           `json:"name"`
	Enabled          bool             `json:"enabled"`
	MatchType        AutoMoveRuleType `json:"matchType"`
	MatchValue       string           `json:"matchValue"`
	MatchDisplayName string           `json:"matchDisplayName,omitempty"`
	TargetFolderID   string           `json:"targetFolderId"`
	TargetFolderName string           `json:"targetFolderName"`
	CreatedAt        time.Time        `json:"createdAt"`
	MatchedCount     int              `json:"matchedCount,omitempty"`
}

// Normalize 规范化规则字段并补齐默认值。
func (r *AutoMoveRule) Normalize() {
	if r == nil {
		return
	}
	r.AccountID = strings.TrimSpace(r.AccountID)
	r.MatchValue = strings.TrimSpace(r.MatchValue)
	r.MatchDisplayName = strings.TrimSpace(r.MatchDisplayName)
	r.TargetFolderID = strings.TrimSpace(r.TargetFolderID)
	r.TargetFolderName = strings.TrimSpace(r.TargetFolderName)
	if r.MatchType != RuleMatchSubject {
		r.MatchType = RuleMatchSender
	}
	if r.MatchType == RuleMatchSender {
		// 若用户输入包含尖括号格式（如 "品质服务部 <pzfwb@...>"），自动提取纯邮箱地址
		if _, email := ParseAddress(r.MatchValue); email != "" {
			r.MatchValue = strings.ToLower(strings.TrimSpace(email))
		} else {
			r.MatchValue = strings.ToLower(r.MatchValue)
		}
	}
	if r.TargetFolderName == "" {
		r.TargetFolderName = r.TargetFolderID
	}
	if strings.TrimSpace(r.Name) == "" {
		r.Name = r.DefaultName()
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
}

// DefaultName 生成简洁易读的默认规则名称。
func (r AutoMoveRule) DefaultName() string {
	switch r.MatchType {
	case RuleMatchSubject:
		return fmt.Sprintf("主题含「%s」", strings.TrimSpace(r.MatchValue))
	default:
		label := strings.TrimSpace(r.MatchDisplayName)
		if label == "" {
			label = strings.TrimSpace(r.MatchValue)
		}
		return fmt.Sprintf("来自 %s", label)
	}
}

// Validate 校验规则基本完整性。
func (r AutoMoveRule) Validate() error {
	if strings.TrimSpace(r.AccountID) == "" {
		return fmt.Errorf("请选择所属邮箱账号")
	}
	if strings.TrimSpace(r.MatchValue) == "" {
		if r.MatchType == RuleMatchSubject {
			return fmt.Errorf("请输入主题关键词")
		}
		return fmt.Errorf("请输入发件人邮箱")
	}
	if strings.TrimSpace(r.TargetFolderID) == "" {
		return fmt.Errorf("请选择目标文件夹")
	}
	if strings.EqualFold(strings.TrimSpace(r.TargetFolderID), "INBOX") {
		return fmt.Errorf("目标文件夹不能为收件箱")
	}
	return nil
}

// MatchesFields 基于发件人姓名、发件人邮箱与主题快速判断是否命中规则（零分配/低开销）。
func (r AutoMoveRule) MatchesFields(fromName, fromEmail, subject string) bool {
	if !r.Enabled {
		return false
	}
	val := strings.TrimSpace(r.MatchValue)
	if val == "" {
		return false
	}
	switch r.MatchType {
	case RuleMatchSubject:
		return strings.Contains(strings.ToLower(subject), strings.ToLower(val))
	default:
		lowVal := strings.ToLower(val)
		lowEmail := strings.ToLower(strings.TrimSpace(fromEmail))
		if lowEmail != "" {
			if lowEmail == lowVal {
				return true
			}
			// 支持用户填域名（如 "@cmiot.chinamobile.com" 或 "cmiot.chinamobile.com"）
			if strings.HasPrefix(lowVal, "@") && strings.HasSuffix(lowEmail, lowVal) {
				return true
			}
			if !strings.Contains(lowVal, "@") && strings.Contains(lowEmail, lowVal) {
				return true
			}
		}
		if lowEmail == "" && fromName != "" {
			return strings.Contains(strings.ToLower(fromName), lowVal)
		}
		return false
	}
}

// Matches 判断单封邮件是否命中该自动移动规则。
func (r AutoMoveRule) Matches(msg Message) bool {
	if !r.Enabled || msg.AccountID != r.AccountID {
		return false
	}
	return r.MatchesFields(msg.FromName, msg.FromEmail, msg.Subject)
}

// IsDuplicate 判断两条规则在所属账号、匹配条件与目标文件夹上是否实质重复。
func (r AutoMoveRule) IsDuplicate(other AutoMoveRule) bool {
	return r.AccountID == other.AccountID &&
		r.MatchType == other.MatchType &&
		strings.EqualFold(strings.TrimSpace(r.MatchValue), strings.TrimSpace(other.MatchValue)) &&
		r.TargetFolderID == other.TargetFolderID
}
