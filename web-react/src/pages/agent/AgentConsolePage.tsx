import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Alert, App, Button, Card, Empty, Form, Input, Skeleton, Space, Switch, Table, Tag, Tooltip, Typography } from 'antd'
import {
  ApiOutlined,
  AppstoreOutlined,
  ExperimentOutlined,
  KeyOutlined,
  ReloadOutlined,
  RobotOutlined,
  SaveOutlined,
  ThunderboltOutlined,
  ToolOutlined,
} from '@ant-design/icons'
import {
  getLLMConfig,
  getRuntimeStatus,
  listAgentModes,
  saveLLMConfig,
  setActiveMode,
  toggleAgentPlugin,
} from '@/api/agentRuntime'
import type { AgentMode, AgentPlugin, RuntimeStatus } from '@/types'
import ScheduledTasksSection from './ScheduledTasksSection'
import TokenUsageSection from './TokenUsageSection'
import styles from './AgentConsolePage.module.scss'

const { Title, Text } = Typography

function parsePluginNames(raw: string): string[] {
  try {
    const arr = JSON.parse(raw)
    return Array.isArray(arr) ? arr : []
  } catch {
    return []
  }
}

export default function AgentConsolePage() {
  const { message } = App.useApp()
  const [loading, setLoading] = useState(true)
  const [status, setStatus] = useState<RuntimeStatus | null>(null)
  const [modes, setModes] = useState<AgentMode[]>([])
  const [switching, setSwitching] = useState<string | null>(null)
  const [toggling, setToggling] = useState<string | null>(null)
  const [savingLlm, setSavingLlm] = useState(false)
  const [llmForm] = Form.useForm()
  const llmCardRef = useRef<HTMLDivElement>(null)

  // 全量加载（含骨架屏），仅用于首次进入与手动「刷新」
  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [s, m] = await Promise.all([getRuntimeStatus(), listAgentModes()])
      setStatus(s)
      setModes(m)
    } catch {
      /* 已由 axios 拦截提示 */
    } finally {
      setLoading(false)
    }
  }, [])

  // 静默刷新：切换模式 / 启停插件后后台取最新状态，不闪骨架屏、不弹提示
  const refresh = useCallback(async () => {
    try {
      const [s, m] = await Promise.all([getRuntimeStatus(), listAgentModes()])
      setStatus(s)
      setModes(m)
    } catch {
      /* 已由 axios 拦截提示 */
    }
  }, [])

  // 加载已保存的 LLM 配置回填（api_key 属于密钥，留空不预填）
  const loadLlm = useCallback(async () => {
    try {
      const cfg = await getLLMConfig()
      if (cfg) {
        llmForm.setFieldsValue({ base_url: cfg.base_url, model: cfg.model })
      }
    } catch {
      /* 已提示 */
    }
  }, [llmForm])

  useEffect(() => {
    load()
    loadLlm()
  }, [load, loadLlm])

  const handleSaveLlm = useCallback(async () => {
    setSavingLlm(true)
    try {
      const values = await llmForm.validateFields()
      await saveLLMConfig(values)
      message.success('LLM API 配置已保存并即时生效')
      llmForm.setFieldValue('api_key', '')
      await load() // 刷新状态，让「LLM 配置」标签即时更新
    } catch {
      /* 已提示 */
    } finally {
      setSavingLlm(false)
    }
  }, [llmForm, load, message])

  const scrollToLlm = useCallback(() => {
    llmCardRef.current?.scrollIntoView({ behavior: 'smooth', block: 'center' })
  }, [])

  const handleChooseMode = useCallback(
    async (name: string) => {
      if (name === status?.active_mode?.name) return
      setSwitching(name)
      try {
        await setActiveMode(name)
        await refresh()
      } catch {
        /* 已提示；切换失败不闪页面，保留原模式 */
      } finally {
        setSwitching(null)
      }
    },
    [refresh, status?.active_mode?.name],
  )

  const handleTogglePlugin = useCallback(
    async (name: string, enabled: boolean) => {
      setToggling(name)
      try {
        await toggleAgentPlugin(name, enabled)
        await refresh()
      } catch {
        /* 已提示；失败保留原开关状态 */
      } finally {
        setToggling(null)
      }
    },
    [refresh],
  )

  const pluginRows = useMemo(() => status?.plugins ?? [], [status])

  const columns = useMemo(
    () => [
      {
        title: '插件',
        dataIndex: 'name',
        key: 'name',
        render: (name: string) => (
          <Space>
            <span className={styles.pluginIcon}><ExperimentOutlined /></span>
            <Text strong style={{ fontFamily: 'var(--font-mono, monospace)' }}>{name}</Text>
          </Space>
        ),
      },
      {
        title: '版本',
        dataIndex: 'version',
        key: 'version',
        width: 90,
        render: (v: string) => <Text type="secondary">v{v}</Text>,
      },
      {
        title: '说明',
        dataIndex: 'description',
        key: 'description',
        render: (d: string) => <Text type="secondary">{d}</Text>,
      },
      {
        title: '类型',
        dataIndex: 'is_builtin',
        key: 'is_builtin',
        width: 90,
        render: (b: boolean) => (b ? <Tag color="blue">内置</Tag> : <Tag>扩展</Tag>),
      },
      {
        title: '启用',
        key: 'enabled',
        width: 80,
        render: (_: unknown, row: AgentPlugin) => (
          <Switch
            size="small"
            checked={row.enabled}
            loading={toggling === row.name}
            onChange={(checked) => handleTogglePlugin(row.name, checked)}
          />
        ),
      },
    ],
    [handleTogglePlugin, toggling],
  )

  if (loading) {
    return (
      <div className={styles.page}>
        <div style={{ marginBottom: 24 }}><Skeleton active paragraph={{ rows: 1 }} /></div>
        <Skeleton active paragraph={{ rows: 6 }} />
      </div>
    )
  }

  if (!status) {
    return (
      <div className={styles.page}>
        <Empty description="运行模式 / 插件状态加载失败，请检查后端服务" />
      </div>
    )
  }

  const activeMode = status.active_mode
  const activeTools = status.registered_tools ?? []
  const llmOk = status.llm_configured

  return (
    <div className={styles.page}>
      {/* 页头 */}
      <div className={styles.header}>
        <div>
          <Title level={4} style={{ marginBottom: 4 }}>
            <RobotOutlined /> 智能体管理
          </Title>
        </div>
        <Button icon={<ReloadOutlined />} onClick={load}>刷新</Button>
      </div>

      {/* 运行状态 */}
      <div className={styles.statusBar}>
        <div className={styles.statusItem}>
          <span className={styles.statusLabel}>当前模式</span>
          <Tag color="blue" className={styles.modeTag}>
            {activeMode?.name ?? '—'}
          </Tag>
        </div>
        <div className={styles.statusItem}>
          <span className={styles.statusLabel}>可用工具</span>
          <Space wrap size={4}>
            {activeTools.length ? (
              activeTools.map((t) => (
                <Tag key={t} icon={<ToolOutlined />} className={styles.toolTag}>{t}</Tag>
              ))
            ) : (
              <Text type="secondary">无</Text>
            )}
          </Space>
        </div>
        <div className={styles.statusItem}>
          <span className={styles.statusLabel}>LLM 配置</span>
          <Tag color={llmOk ? 'green' : 'red'}>{llmOk ? '已配置' : '未配置'}</Tag>
        </div>
      </div>

      {!llmOk && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 24 }}
          message="LLM API 尚未配置"
          description="当前对话将返回降级提示“抱歉，我无法回答你的问题，请检查 LLM API 配置是否正确”。请在下方「LLM API 配置」中填写接口地址、API Key 与模型后保存。"
          action={
            <Button size="small" icon={<KeyOutlined />} onClick={scrollToLlm}>去配置</Button>
          }
        />
      )}

      {/* LLM API 配置 */}
      <div className={styles.section} ref={llmCardRef}>
        <div className={styles.sectionTitle}>
          <KeyOutlined /> LLM API 配置
          <Text type="secondary" className={styles.sectionHint}>填写后保存即时生效，无需重启后端</Text>
          {llmOk && <Tag color="green" style={{ marginInlineStart: 8 }}>已配置</Tag>}
        </div>
        <Card className={styles.llmCard} variant="borderless">
          <Form
            form={llmForm}
            layout="vertical"
            onFinish={handleSaveLlm}
            style={{ maxWidth: 560 }}
          >
            <Form.Item
              label="接口 Base URL"
              name="base_url"
              rules={[{ required: true, message: '请输入接口地址' }]}
              extra="OpenAI 兼容接口，如 https://api.openai.com/v1 或豆包/DeepSeek 等聚合网关"
            >
              <Input prefix={<ApiOutlined />} placeholder="https://api.openai.com/v1" />
            </Form.Item>
            <Form.Item
              label="API Key"
              name="api_key"
              extra={llmOk ? '已保存密钥，留空则不修改' : '留空保存会保留已存密钥'}
            >
              <Input.Password prefix={<KeyOutlined />} placeholder={llmOk ? '已配置（留空保持）' : '输入 LLM API Key'} autoComplete="new-password" />
            </Form.Item>
            <Form.Item
              label="模型"
              name="model"
              rules={[{ required: true, message: '请输入模型名' }]}
            >
              <Input placeholder="如 gpt-4o / deepseek-chat" />
            </Form.Item>
            <Button type="primary" htmlType="submit" icon={<SaveOutlined />} loading={savingLlm}>
              保存配置
            </Button>
          </Form>
        </Card>
      </div>

      {/* 模式选择 */}
      <div className={styles.section}>
        <div className={styles.sectionTitle}>
          <ThunderboltOutlined /> 运行模式
          <Text type="secondary" className={styles.sectionHint}>选择当前生效的模式，切换即时生效（无需重启）</Text>
        </div>
        <div className={styles.modeGrid}>
          {modes.map((m, i) => {
            const isActive = m.name === activeMode?.name
            const plugins = parsePluginNames(m.plugin_names)
            return (
              <div
                key={m.name}
                className={`${styles.modeCard} ${isActive ? styles.modeActive : ''}`}
                style={{ animationDelay: `${i * 80}ms` }}
                onClick={() => handleChooseMode(m.name)}
              >
                {isActive && <div className={styles.ribbon}>运行中</div>}
                <div className={styles.modeName}>
                  <span className={styles.modeIndex}>{String(m.name).slice(0, 1).toUpperCase()}</span>
                  {m.name}
                </div>
                <div className={styles.modeDesc}>{m.description}</div>
                <div className={styles.modePlugins}>
                  {plugins.map((p) => (
                    <Tag key={p} className={styles.pluginTag}>{p}</Tag>
                  ))}
                </div>
                <Button
                  block
                  type={isActive ? 'primary' : 'default'}
                  shape="round"
                  loading={switching === m.name}
                  onClick={(e) => {
                    e.stopPropagation()
                    handleChooseMode(m.name)
                  }}
                >
                  {isActive ? '当前运行模式' : '切换到此模式'}
                </Button>
              </div>
            )
          })}
        </div>
      </div>

      {/* 定时任务（cron 调度 + 无人值守运行 + 报告导出） */}
      <ScheduledTasksSection />

      {/* Token 用量（最近 14 天消耗曲线） */}
      <TokenUsageSection />

      {/* 插件管理 */}
      <div className={styles.section}>
        <div className={styles.sectionTitle}>
          <AppstoreOutlined /> 插件管理
          <Text type="secondary" className={styles.sectionHint}>启停插件会影响当前模式的实际能力</Text>
        </div>
        <div className={styles.tableCard}>
          <Table
            rowKey="name"
            columns={columns}
            dataSource={pluginRows}
            pagination={false}
            className={styles.table}
          />
        </div>
      </div>

      <div className={styles.footnote}>
        <ApiOutlined /> 仅内置与本项目相关的插件；RAG / 报告生成等依赖外部数据的能力暂未实现。
        <Tooltip title="如需扩展新工具，可在 server/internal/plugins 下新增插件并在内核中注册。">
          <Text type="secondary" className={styles.footnoteLink}>如何扩展 ›</Text>
        </Tooltip>
      </div>
    </div>
  )
}