// ============================================================
// 定时任务区块（智能体管理页）：任务列表 / 新建编辑 / 立即运行 / 运行历史
// 设计要点：
// - 无人值守安全：白名单仅展示只读工具（危险工具后端一律自动拒绝，无需前端选择）
// - 立即运行为异步：拿到 run_id 后打开运行历史抽屉并轮询至完成
// - 报告产出：结果中的 xlsx/docx 文件直接给下载链接；「导出 PDF」用浏览器自带
//   window.print() 把 Markdown 结果渲染成打印页另存 PDF（无需后端 PDF 引擎）
// ============================================================
import { useCallback, useEffect, useRef, useState } from 'react'
import {
  App, AutoComplete, Button, Drawer, Empty, Form, Input, Modal, Select, Space, Switch, Table, Tag, Typography,
} from 'antd'
import {
  ClockCircleOutlined, DeleteOutlined, EditOutlined, FileExcelOutlined, FilePdfOutlined,
  HistoryOutlined, PlusOutlined, ThunderboltOutlined,
} from '@ant-design/icons'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import {
  createScheduledTask, deleteScheduledTask, getTaskRun, listScheduledTasks, listTaskRuns,
  runScheduledTaskNow, toggleScheduledTask, updateScheduledTask,
} from '@/api/agentTasks'
import type { AgentScheduledTask, AgentTaskRun } from '@/types'
import styles from './AgentConsolePage.module.scss'

const { Text, Paragraph } = Typography
const { TextArea } = Input

/** 无人值守可用的只读工具白名单选项（与后端插件注册的工具一致；危险工具不提供） */
const SAFE_TOOL_OPTIONS = [
  { value: 'query_detection_stats', label: 'query_detection_stats · 检测统计' },
  { value: 'get_defect_context', label: 'get_defect_context · 缺陷知识' },
  { value: 'check_compliance', label: 'check_compliance · SOP 合规' },
  { value: 'generate_report', label: 'generate_report · 质检报告内容' },
  { value: 'export_report', label: 'export_report · 导出报告文件' },
  { value: 'analyze_result_image', label: 'analyze_result_image · 结果图分析' },
  { value: 'fs_list', label: 'fs_list · 沙箱列目录' },
  { value: 'fs_read', label: 'fs_read · 沙箱读文件' },
  { value: 'web_fetch', label: 'web_fetch · 抓取网页' },
]

/** 常用 cron 快捷预设 */
const CRON_PRESETS = [
  { value: '0 8 * * *', label: '每天 08:00' },
  { value: '0 8 * * 1', label: '每周一 08:00' },
  { value: '0 8,20 * * *', label: '每天 08:00 / 20:00' },
  { value: '0 */2 * * *', label: '每 2 小时' },
  { value: '@every 1h', label: '每小时（@every）' },
  { value: '*/1 * * * *', label: '每分钟（调试用）' },
]

/** 渲染运行结果 Markdown（marked → DOMPurify，与对话面板同套路防 XSS） */
function renderMarkdown(content: string): string {
  const html = marked.parse(content, { async: false }) as string
  return DOMPurify.sanitize(html, { USE_PROFILES: { html: true } })
}

/** 用浏览器自带打印能力把 Markdown 结果另存 PDF（新开窗口 → 渲染 → print） */
function printRunAsPdf(title: string, markdown: string): void {
  const html = renderMarkdown(markdown)
  const w = window.open('', '_blank', 'width=900,height=700')
  if (!w) return
  w.document.write(
    `<html><head><meta charset="utf-8"><title>${title}</title><style>
      body{font-family:"Microsoft YaHei",-apple-system,sans-serif;max-width:800px;margin:0 auto;padding:40px;color:#1f2329;line-height:1.7}
      h1{font-size:22px;border-bottom:2px solid #1677ff;padding-bottom:8px}
      h2{font-size:17px;margin-top:24px}
      table{border-collapse:collapse;width:100%}th,td{border:1px solid #d9d9d9;padding:6px 10px;text-align:left}
      code{background:#f5f5f5;padding:2px 4px;border-radius:4px}
      blockquote{border-left:4px solid #d9d9d9;margin:0;padding-left:12px;color:#666}
    </style></head><body>${html}</body></html>`,
  )
  w.document.close()
  w.focus()
  w.print()
}

export default function ScheduledTasksSection() {
  const { message, modal } = App.useApp()
  const [tasks, setTasks] = useState<AgentScheduledTask[]>([])
  const [loading, setLoading] = useState(true)
  const [togglingId, setTogglingId] = useState<number | null>(null)

  // 新建/编辑弹窗
  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<AgentScheduledTask | null>(null)
  const [saving, setSaving] = useState(false)
  const [form] = Form.useForm()

  // 运行历史抽屉
  const [drawerTask, setDrawerTask] = useState<AgentScheduledTask | null>(null)
  const [runs, setRuns] = useState<AgentTaskRun[]>([])
  const [runsLoading, setRunsLoading] = useState(false)
  const pollTimer = useRef<ReturnType<typeof setTimeout> | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setTasks(await listScheduledTasks())
    } catch {
      /* 已由 axios 拦截静默处理 */
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    load()
    return () => {
      if (pollTimer.current) clearTimeout(pollTimer.current)
    }
  }, [load])

  // ---------- 新建 / 编辑 ----------
  const openCreate = useCallback(() => {
    setEditing(null)
    form.resetFields()
    form.setFieldsValue({ cron_expr: '0 8 * * *', enabled: true, report_enabled: false, tool_whitelist: [] })
    setModalOpen(true)
  }, [form])

  const openEdit = useCallback((task: AgentScheduledTask) => {
    setEditing(task)
    form.resetFields()
    form.setFieldsValue({
      name: task.name,
      cron_expr: task.cron_expr,
      prompt_template: task.prompt_template,
      tool_whitelist: (() => {
        try {
          const arr = JSON.parse(task.tool_whitelist)
          return Array.isArray(arr) ? arr : []
        } catch {
          return []
        }
      })(),
      report_enabled: task.report_enabled,
      enabled: task.enabled,
    })
    setModalOpen(true)
  }, [form])

  const handleSave = useCallback(async () => {
    setSaving(true)
    try {
      const values = await form.validateFields()
      const req = {
        name: values.name,
        cron_expr: values.cron_expr.trim(),
        prompt_template: values.prompt_template,
        tool_whitelist: values.tool_whitelist ?? [],
        report_enabled: values.report_enabled ?? false,
        enabled: values.enabled ?? true,
      }
      if (editing) {
        await updateScheduledTask(editing.id, req)
        message.success('定时任务已更新')
      } else {
        await createScheduledTask(req)
        message.success('定时任务已创建')
      }
      setModalOpen(false)
      await load()
    } catch {
      /* 表单校验或接口错误已提示 */
    } finally {
      setSaving(false)
    }
  }, [editing, form, load, message])

  // ---------- 启停 / 删除 ----------
  const handleToggle = useCallback(async (task: AgentScheduledTask, enabled: boolean) => {
    setTogglingId(task.id)
    try {
      await toggleScheduledTask(task.id, enabled)
      await load()
    } catch {
      /* 已提示；失败保留原开关状态 */
    } finally {
      setTogglingId(null)
    }
  }, [load])

  const handleDelete = useCallback((task: AgentScheduledTask) => {
    modal.confirm({
      title: '删除定时任务',
      content: `确定删除「${task.name}」吗？其全部运行历史将一并删除，该操作不可恢复。`,
      okText: '删除',
      okType: 'danger',
      cancelText: '取消',
      onOk: async () => {
        await deleteScheduledTask(task.id)
        message.success('已删除')
        await load()
      },
    })
  }, [load, message, modal])

  // ---------- 立即运行 + 轮询 ----------
  const pollRun = useCallback((runId: number, taskId: number) => {
    pollTimer.current = setTimeout(async () => {
      try {
        const run = await getTaskRun(runId)
        if (run.status === 'running') {
          pollRun(runId, taskId)
          return
        }
        if (run.status === 'success') {
          message.success('任务运行完成')
        } else {
          message.error(`任务运行失败：${run.error_msg || '未知错误'}`)
        }
        setRuns((prev) => prev.map((r) => (r.id === runId ? run : r)))
        await load()
      } catch {
        /* 轮询失败静默，下一轮继续 */
        pollRun(runId, taskId)
      }
    }, 2000)
  }, [load])

  const openRuns = useCallback(async (task: AgentScheduledTask) => {
    setDrawerTask(task)
    setRunsLoading(true)
    try {
      setRuns(await listTaskRuns(task.id))
    } finally {
      setRunsLoading(false)
    }
  }, [])

  const handleRunNow = useCallback(async (task: AgentScheduledTask) => {
    try {
      const { run_id } = await runScheduledTaskNow(task.id)
      message.info('任务已开始运行，请在运行历史中查看进度')
      await openRuns(task)
      // 抽屉里先展示 running 占位
      setRuns((prev) => [{
        id: run_id, task_id: task.id, started_at: new Date().toISOString(),
        finished_at: null, status: 'running', result_summary: '', report_file: '', error_msg: '',
      }, ...prev])
      pollRun(run_id, task.id)
    } catch {
      /* 已提示 */
    }
  }, [openRuns, pollRun])

  const columns = [
    {
      title: '任务',
      dataIndex: 'name',
      key: 'name',
      render: (name: string, row: AgentScheduledTask) => (
        <Space direction="vertical" size={0}>
          <Text strong>{name}</Text>
          <Text type="secondary" style={{ fontSize: 12 }}>
            <ClockCircleOutlined /> 下次运行：{row.next_run_at ? new Date(row.next_run_at).toLocaleString() : '—'}
          </Text>
        </Space>
      ),
    },
    {
      title: 'Cron',
      dataIndex: 'cron_expr',
      key: 'cron_expr',
      width: 130,
      render: (v: string) => <Tag className={styles.cronTag}>{v}</Tag>,
    },
    {
      title: '工具白名单',
      dataIndex: 'tool_whitelist',
      key: 'tool_whitelist',
      width: 200,
      render: (raw: string) => {
        try {
          const arr: string[] = JSON.parse(raw)
          return Array.isArray(arr) && arr.length ? (
            <Space wrap size={4}>{arr.map((t) => <Tag key={t} className={styles.toolTag}>{t}</Tag>)}</Space>
          ) : (
            <Text type="secondary">全部只读工具</Text>
          )
        } catch {
          return <Text type="secondary">全部只读工具</Text>
        }
      },
    },
    {
      title: '报告',
      dataIndex: 'report_enabled',
      key: 'report_enabled',
      width: 70,
      render: (v: boolean) => (v ? <Tag color="blue" icon={<FileExcelOutlined />}>导出</Tag> : <Text type="secondary">—</Text>),
    },
    {
      title: '上次运行',
      dataIndex: 'last_run_at',
      key: 'last_run_at',
      width: 150,
      render: (v: string | null) => (v ? new Date(v).toLocaleString() : <Text type="secondary">未运行</Text>),
    },
    {
      title: '启用',
      dataIndex: 'enabled',
      key: 'enabled',
      width: 70,
      render: (_: unknown, row: AgentScheduledTask) => (
        <Switch size="small" checked={row.enabled} loading={togglingId === row.id}
          onChange={(checked) => handleToggle(row, checked)} />
      ),
    },
    {
      title: '操作',
      key: 'actions',
      width: 230,
      render: (_: unknown, row: AgentScheduledTask) => (
        <Space size={4}>
          <Button size="small" type="link" icon={<ThunderboltOutlined />} onClick={() => handleRunNow(row)}>运行</Button>
          <Button size="small" type="link" icon={<HistoryOutlined />} onClick={() => openRuns(row)}>历史</Button>
          <Button size="small" type="link" icon={<EditOutlined />} onClick={() => openEdit(row)}>编辑</Button>
          <Button size="small" type="link" danger icon={<DeleteOutlined />} onClick={() => handleDelete(row)}>删除</Button>
        </Space>
      ),
    },
  ]

  const statusTag = (status: AgentTaskRun['status']) => {
    if (status === 'success') return <Tag color="green">成功</Tag>
    if (status === 'failed') return <Tag color="red">失败</Tag>
    return <Tag color="blue">运行中…</Tag>
  }

  return (
    <div className={styles.section}>
      <div className={styles.sectionTitle}>
        <ClockCircleOutlined /> 定时任务
        <Text type="secondary" className={styles.sectionHint}>
          cron 周期触发，无人值守运行（仅只读工具，危险操作自动拒绝）；结果可导出 xlsx/docx 报告
        </Text>
        <Button size="small" type="primary" icon={<PlusOutlined />} onClick={openCreate} style={{ marginInlineStart: 'auto' }}>
          新建任务
        </Button>
      </div>
      <div className={styles.tableCard}>
        <Table
          rowKey="id"
          columns={columns}
          dataSource={tasks}
          loading={loading}
          pagination={false}
          locale={{ emptyText: <Empty description="暂无定时任务，点击右上角「新建任务」创建" /> }}
          className={styles.table}
        />
      </div>

      {/* 新建 / 编辑弹窗 */}
      <Modal
        title={editing ? `编辑任务：${editing.name}` : '新建定时任务'}
        open={modalOpen}
        onCancel={() => setModalOpen(false)}
        onOk={handleSave}
        confirmLoading={saving}
        okText="保存"
        cancelText="取消"
        width={640}
      >
        <Form form={form} layout="vertical">
          <Form.Item label="任务名称" name="name" rules={[{ required: true, message: '请输入任务名称' }]}>
            <Input placeholder="如：每日 NG 记录巡检汇总" />
          </Form.Item>
          <Form.Item label="Cron 表达式" name="cron_expr" rules={[{ required: true, message: '请输入 cron 表达式' }]}
            extra="标准 5 段 cron（分 时 日 月 周），也支持 @every 1h 简写">
            <AutoComplete
              options={CRON_PRESETS}
              placeholder="选择预设或直接输入，如 0 8 * * *"
            />
          </Form.Item>
          <Form.Item label="任务提示词" name="prompt_template" rules={[{ required: true, message: '请输入任务提示词' }]}
            extra="支持变量：{{today}} 今日 / {{yesterday}} 昨日 / {{now}} 当前时间">
            <TextArea rows={4} placeholder={'统计 {{yesterday}} 的检测记录：\n1. 汇总 NG 总数与主要缺陷类型\n2. 给出今日质量关注点'} />
          </Form.Item>
          <Form.Item label="工具白名单（可多选，留空 = 全部只读工具）" name="tool_whitelist">
            <Select mode="multiple" options={SAFE_TOOL_OPTIONS} placeholder="不选则允许全部只读工具" allowClear />
          </Form.Item>
          <Space size="large">
            <Form.Item label="运行中导出报告" name="report_enabled" valuePropName="checked"
              extra="提示智能体在运行时调用 export_report 生成 xlsx 文件">
              <Switch size="small" />
            </Form.Item>
            <Form.Item label="启用任务" name="enabled" valuePropName="checked">
              <Switch size="small" />
            </Form.Item>
          </Space>
        </Form>
      </Modal>

      {/* 运行历史抽屉 */}
      <Drawer
        title={`运行历史：${drawerTask?.name ?? ''}`}
        open={!!drawerTask}
        onClose={() => {
          setDrawerTask(null)
          if (pollTimer.current) clearTimeout(pollTimer.current)
        }}
        width={640}
        destroyOnHidden
      >
        {runsLoading ? (
          <Empty description="加载中…" />
        ) : runs.length === 0 ? (
          <Empty description="该任务还没有运行记录" />
        ) : (
          <Space direction="vertical" size={16} style={{ width: '100%' }}>
            {runs.map((run) => (
              <div key={run.id} className={styles.runCard}>
                <div className={styles.runHead}>
                  <Space>
                    {statusTag(run.status)}
                    <Text type="secondary" style={{ fontSize: 12 }}>
                      {new Date(run.started_at).toLocaleString()}
                      {run.finished_at ? ` → ${new Date(run.finished_at).toLocaleTimeString()}` : ''}
                    </Text>
                  </Space>
                  <Space size={4}>
                    {run.report_file && (
                      <Button size="small" type="link" icon={<FileExcelOutlined />}
                        href={`/reports/${run.report_file}`} target="_blank">
                        下载报告
                      </Button>
                    )}
                    {run.status === 'success' && run.result_summary && (
                      <Button size="small" type="link" icon={<FilePdfOutlined />}
                        onClick={() => printRunAsPdf(`定时任务 · ${drawerTask?.name ?? ''}`, run.result_summary)}>
                        导出 PDF
                      </Button>
                    )}
                  </Space>
                </div>
                {run.status === 'failed' && (
                  <Paragraph type="danger" style={{ marginBottom: 8 }}>{run.error_msg}</Paragraph>
                )}
                {run.result_summary && (
                  <div
                    className={styles.runResult}
                    // 结果已过 DOMPurify 白名单过滤，仅保留安全 HTML
                    dangerouslySetInnerHTML={{ __html: renderMarkdown(run.result_summary) }}
                  />
                )}
                {run.status === 'running' && <Text type="secondary">智能体正在无人值守执行，请稍候…</Text>}
              </div>
            ))}
          </Space>
        )}
      </Drawer>
    </div>
  )
}
