package service

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/BBtacker/BCDD/server/internal/agent"
	"github.com/BBtacker/BCDD/server/internal/database"
	"github.com/BBtacker/BCDD/server/internal/model"
)

// TriggerService 事件触发型 Agent 任务：
// 复用定时任务的无人值守运行内核（RunHeadless），由业务事件（而非 cron）驱动——
// 新 NG 记录入库时自动跑一次成因分析并写入通知中心。
// 全部异步执行，绝不阻塞检测主流程；分析失败仅记日志。
type TriggerService struct {
	kernel *agent.AgentKernel
}

func NewTriggerService(kernel *agent.AgentKernel) *TriggerService {
	return &TriggerService{kernel: kernel}
}

// ngAnalysisWhitelist NG 成因分析允许的只读工具（无人值守，危险工具本就被剔除）
var ngAnalysisWhitelist = []string{"kb_search", "defect_context", "detection_stats"}

// HandleNGRecord 新 NG 记录入库后的异步成因分析入口（detection.OnNGRecord 回调）。
func (t *TriggerService) HandleNGRecord(userID, recordID uint, defectType string, confidence, area float64) {
	if t.kernel == nil || database.DB == nil {
		return
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[Trigger] NG 成因分析 panic(记录#%d): %v", recordID, r)
			}
		}()

		defect := strings.TrimSpace(defectType)
		if defect == "" {
			defect = "未知类型"
		}
		prompt := fmt.Sprintf(
			"检测系统刚入库一条不合格（NG）记录，请你作为质检专家做一次简明的成因分析。\n\n"+
				"检测记录：#%d\n缺陷类型：%s\n置信度：%.2f\n缺陷面积占比：%.2f%%\n\n"+
				"请结合知识库 SOP、该记录详情与近期检测统计回答：\n"+
				"1. 该缺陷最可能的形成原因（结合 SOP 中的工艺参数）\n"+
				"2. 建议的处置措施\n"+
				"3. 是否需要复检/抽检建议\n"+
				"回答控制在 300 字内，分点输出。",
			recordID, defect, confidence, area)

		text, _, err := t.kernel.RunHeadless(context.Background(), userID, prompt, ngAnalysisWhitelist, log.Printf)
		if err != nil {
			log.Printf("[Trigger] NG 成因分析失败(记录#%d): %v", recordID, err)
			return
		}
		title := fmt.Sprintf("NG 成因分析：记录 #%d（%s）", recordID, defect)
		agent.PushNotification(database.DB, userID, model.NotifyTypeTask, title, truncateStr(text, 500), recordID)
		log.Printf("[Trigger] NG 成因分析完成(记录#%d)并已通知", recordID)
	}()
}
