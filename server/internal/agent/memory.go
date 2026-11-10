package agent

import (
	"fmt"
	"log"
	"strings"

	"github.com/BBtacker/BCDD/server/internal/model"
)

// 长期记忆（Long-term Memory）：
// 每轮对话结束后异步用 LLM 从问答中提炼值得跨会话记住的短句（用户偏好、常用结论、
// 术语翻译习惯等），落 agent_memories 表；下一轮对话注入 system prompt，
// 实现"越用越懂用户"。全部操作降级安全：DB 不可用或提炼失败仅记日志，绝不阻塞主流程。

const (
	memoryMaxRunes   = 30 // 单条记忆最大字符数
	memoryDistillMax = 3  // 单轮最多沉淀条数
)

// memoryDistillPrompt 引导 LLM 从一轮问答中提炼长期记忆。
const memoryDistillPrompt = "下面是质检智能助手与用户的一轮对话。请从中提炼值得长期记住的信息（用户的偏好、术语翻译习惯、常用结论、工作习惯等），每条不超过 30 字。多条用换行分隔，最多 3 条；若没有值得记住的内容只输出 NONE。不要输出其他任何内容。"

// FormatForPrompt 把用户长期记忆格式化为 system prompt 附加段；无记忆返回空串。
func (k *AgentKernel) FormatForPrompt(userID uint) string {
	if k.db == nil {
		return ""
	}
	rows := k.ListMemories(userID, model.MemoryMaxPerUser)
	if len(rows) == 0 {
		return ""
	}
	lines := make([]string, 0, len(rows))
	for _, m := range rows {
		lines = append(lines, "- "+m.Content)
	}
	return "【用户长期记忆】以下是你在以往交流中记住的关于该用户的信息，回答时可自然运用：\n" + strings.Join(lines, "\n")
}

// distillMemory 从一轮问答中异步提炼长期记忆并落库（TurnLoop goroutine 调用）。
func (k *AgentKernel) distillMemory(userID, sessionID uint, question, answer string) {
	if k.db == nil || !k.LLMConfigured() {
		return
	}
	out, err := k.callChatPlain([]chatMessage{
		{Role: "system", Content: memoryDistillPrompt},
		{Role: "user", Content: "用户提问：" + truncate(question, 500) + "\n\n助手回答：" + truncate(answer, 800)},
	})
	if err != nil {
		log.Printf("[Memory] 记忆提炼 LLM 调用失败: %v", err)
		return
	}
	out = strings.TrimSpace(out)
	log.Printf("[Memory] 记忆提炼输出: %q", truncate(out, 200))
	if out == "" || strings.Contains(strings.ToUpper(out), "NONE") {
		return
	}
	added := 0
	for _, line := range strings.FieldsFunc(out, func(r rune) bool { return r == '\n' || r == '；' || r == ';' }) {
		line = strings.TrimSpace(line)
		line = strings.TrimLeft(line, "-•·0123456789. ")
		if line == "" {
			continue
		}
		if runes := []rune(line); len(runes) > memoryMaxRunes {
			line = string(runes[:memoryMaxRunes])
		}
		if k.AddMemory(userID, line, model.MemorySourceChat, sessionID) {
			added++
			if added >= memoryDistillMax {
				break
			}
		}
	}
}

// AddMemory 新增一条长期记忆：完全相同内容去重；超出单用户上限滚动删除最老。
// 返回是否实际新增。
func (k *AgentKernel) AddMemory(userID uint, content, source string, sessionID uint) bool {
	if k.db == nil {
		return false
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return false
	}
	// 去重：同用户完全相同内容不重复沉淀
	var n int64
	k.db.Model(&model.AgentMemory{}).Where("user_id = ? AND content = ?", userID, content).Count(&n)
	if n > 0 {
		return false
	}
	if err := k.db.Create(&model.AgentMemory{UserID: userID, Content: content, Source: source, SessionID: sessionID}).Error; err != nil {
		log.Printf("[Memory] 写入长期记忆失败: %v", err)
		return false
	}
	// 上限控制：超出滚动删除最老（GORM Offset 无 Limit 在本项目 MySQL 下不返回行，先全量取回再内存切片）
	var all []model.AgentMemory
	k.db.Where("user_id = ?", userID).Order("id DESC").Find(&all)
	if len(all) > model.MemoryMaxPerUser {
		for _, old := range all[model.MemoryMaxPerUser:] {
			k.db.Delete(&model.AgentMemory{}, old.ID)
		}
	}
	return true
}

// ListMemories 返回用户长期记忆（新→旧）。
func (k *AgentKernel) ListMemories(userID uint, limit int) []model.AgentMemory {
	if k.db == nil {
		return nil
	}
	if limit <= 0 || limit > model.MemoryMaxPerUser {
		limit = model.MemoryMaxPerUser
	}
	rows := []model.AgentMemory{}
	k.db.Where("user_id = ?", userID).Order("id DESC").Limit(limit).Find(&rows)
	return rows
}

// DeleteMemory 删除一条长期记忆（归属校验：只能删自己的）。
func (k *AgentKernel) DeleteMemory(userID, memoryID uint) error {
	if k.db == nil {
		return fmt.Errorf("数据库不可用")
	}
	res := k.db.Where("id = ? AND user_id = ?", memoryID, userID).Delete(&model.AgentMemory{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("记忆不存在")
	}
	return nil
}
