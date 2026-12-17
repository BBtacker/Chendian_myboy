package worker

import (
	"fmt"
	"sync"
	"time"

	"faceTest/backend/common/model"
	"faceTest/backend/diagnosis/internal/svc"

	"github.com/zeromicro/go-zero/core/logx"
	"gorm.io/gorm"
)

const (
	defaultWorkers  = 2
	queueCapacity   = 128
	recoverInterval = 15 * time.Second
	// 超过该时长仍处于 processing 的任务视为上次执行中断，可被重新抢占
	staleProcessing = 5 * time.Minute
)

// Worker 诊断任务进程内工作池。
// 设计目标：去掉 RabbitMQ / Outbox / 死信队列后，仍保证
//  1. 提交接口毫秒级返回（只写 diagnosis_task，然后入内存队列）；
//  2. 同一条任务同一时刻只会被一个 worker 执行（乐观锁抢占）；
//  3. 进程重启/异常退出后，pending / 超时的 processing 任务会被自动重新入队并继续执行；
//  4. 单个任务执行失败只影响自身，任务被标记为 failed 并记录原因。
type Worker struct {
	svcCtx   *svc.ServiceContext
	queue    chan uint64
	stopCh   chan struct{}
	wg       sync.WaitGroup
	stopOnce sync.Once
}

func NewWorker(svcCtx *svc.ServiceContext) *Worker {
	return &Worker{
		svcCtx: svcCtx,
		queue:  make(chan uint64, queueCapacity),
		stopCh: make(chan struct{}),
	}
}

// Enqueue 非阻塞入队；队列满时任务保持 pending，由恢复扫描稍后重新入队
func (w *Worker) Enqueue(taskID uint64) {
	if taskID == 0 {
		return
	}
	select {
	case w.queue <- taskID:
	default:
		logx.Errorf("诊断任务队列已满，taskID=%d 暂留 pending，将由恢复扫描重新入队", taskID)
	}
}

// Start 启动消费者与恢复扫描（非阻塞）
func (w *Worker) Start() {
	n := w.svcCtx.Config.Diagnosis.Workers
	if n <= 0 {
		n = defaultWorkers
	}
	for i := 0; i < n; i++ {
		w.wg.Add(1)
		go w.workerLoop(i + 1)
	}
	w.wg.Add(1)
	go w.recoverLoop()

	logx.Infof("诊断工作池已启动: workers=%d, queue_capacity=%d", n, queueCapacity)
}

// Stop 通知工作池退出并等待正在执行的任务结束
func (w *Worker) Stop() {
	w.stopOnce.Do(func() {
		close(w.stopCh)
		w.wg.Wait()
		logx.Info("诊断工作池已停止")
	})
}

func (w *Worker) workerLoop(id int) {
	defer w.wg.Done()
	for {
		select {
		case taskID := <-w.queue:
			w.processTask(id, taskID)
		case <-w.stopCh:
			return
		}
	}
}

// recoverLoop 启动时立即扫描一次，此后周期性扫描“滞留”的任务：
//  - 长时间停留在 pending 的任务（例如入队时队列已满、或进程重启）；
//  - 超过 staleProcessing 仍处于 processing 的任务（上一次执行中途崩溃）。
func (w *Worker) recoverLoop() {
	defer w.wg.Done()

	w.scanAndEnqueue(time.Time{})
	ticker := time.NewTicker(recoverInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			w.scanAndEnqueue(time.Now().Add(-staleProcessing))
		case <-w.stopCh:
			return
		}
	}
}

func (w *Worker) scanAndEnqueue(staleBefore time.Time) {
	var ids []uint64
	q := w.svcCtx.DB.Model(&model.DiagnosisTask{}).
		Where("status IN ?", []int8{model.TaskStatusPending, model.TaskStatusProcessing})
	if !staleBefore.IsZero() {
		q = q.Where("update_time < ?", staleBefore)
	}
	if err := q.Order("id ASC").Limit(200).Pluck("id", &ids).Error; err != nil {
		logx.Errorf("扫描待恢复诊断任务失败: %v", err)
		return
	}
	if len(ids) > 0 {
		logx.Infof("发现 %d 个待恢复/滞留的诊断任务，重新入队", len(ids))
	}
	for _, id := range ids {
		w.Enqueue(id)
	}
}

func (w *Worker) processTask(workerID int, taskID uint64) {
	defer func() {
		if r := recover(); r != nil {
			logx.Errorf("[worker-%d] 诊断任务 panic: taskID=%d, err=%v", workerID, taskID, r)
			w.markFailed(taskID, fmt.Sprintf("内部错误: %v", r))
		}
	}()

	var task model.DiagnosisTask
	if err := w.svcCtx.DB.First(&task, taskID).Error; err != nil {
		logx.Errorf("[worker-%d] 加载诊断任务失败: taskID=%d, err=%v", workerID, taskID, err)
		return
	}
	if task.Status == model.TaskStatusCompleted {
		return
	}
	// 正在被其他 worker 正常执行中的任务不要重复抢占（超时才视为崩溃遗留）
	if task.Status == model.TaskStatusProcessing && time.Since(task.UpdateTime) < staleProcessing {
		return
	}

	// 乐观锁抢占：WHERE version = 读取到的版本；并发重复入队只有一个能成功
	claim := w.svcCtx.DB.Model(&model.DiagnosisTask{}).
		Where("id = ? AND version = ? AND status = ?", task.ID, task.Version, task.Status).
		Updates(map[string]interface{}{
			"status":        model.TaskStatusProcessing,
			"version":       task.Version + 1,
			"retry_count":   gorm.Expr("retry_count + 1"),
			"error_message": "",
		})
	if claim.Error != nil {
		logx.Errorf("[worker-%d] 抢占诊断任务失败: taskID=%d, err=%v", workerID, taskID, claim.Error)
		return
	}
	if claim.RowsAffected == 0 {
		logx.Infof("[worker-%d] 诊断任务已被其他执行者抢占或已完成，跳过: taskID=%d", workerID, taskID)
		return
	}
	task.Status = model.TaskStatusProcessing
	task.RetryCount++

	logx.Infof("[worker-%d] 开始执行诊断任务: taskID=%d, taskNo=%s", workerID, task.ID, task.TaskNo)
	if err := w.executeDiagnosisPipeline(task); err != nil {
		logx.Errorf("[worker-%d] 诊断任务失败: taskID=%d, taskNo=%s, err=%v", workerID, task.ID, task.TaskNo, err)
		w.markFailed(task.ID, err.Error())
	}
}

func (w *Worker) markFailed(taskID uint64, msg string) {
	now := time.Now()
	err := w.svcCtx.DB.Model(&model.DiagnosisTask{}).
		Where("id = ? AND status <> ?", taskID, model.TaskStatusCompleted).
		Updates(map[string]interface{}{
			"status":        model.TaskStatusFailed,
			"error_message": truncateRunes(msg, 1000),
			"complete_time": now,
		}).Error
	if err != nil {
		logx.Errorf("更新诊断任务失败状态出错: taskID=%d, err=%v", taskID, err)
	}
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}