import { useCallback, useEffect, useMemo, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { Alert, Button, Card, Input, Segmented, Tag, App } from 'antd'
import {
  CloudUploadOutlined,
  PictureOutlined,
  RocketOutlined,
  ReloadOutlined,
  HistoryOutlined,
  ExperimentOutlined,
  RobotOutlined,
} from '@ant-design/icons'
import FileUpload from '@/components/upload/FileUpload'
import DefectImage from '@/components/detection/DefectImage'
import { useAppStore } from '@/stores/app'
import { runBatchDetection } from '@/api/batches'
import { MODE_LIST } from '@/mock/modes'
import { USE_MOCK } from '@/config'
import type { BatchImage, BatchRecord, CoatingMode, UploadFileItem } from '@/types'
import styles from './DetectionPage.module.scss'

interface QueueItem {
  file?: File
  preview?: string
}

export default function DetectionPage() {
  const { message } = App.useApp()
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  const [mounted, setMounted] = useState(false)
  const setAgentTarget = useAppStore((s) => s.setAgentTarget)
  const openAgent = useAppStore((s) => s.openAgent)

  const initialMode = (searchParams.get('mode') as CoatingMode) || 'black'
  const [mode, setMode] = useState<CoatingMode>(
    ['black', 'yellow', 'general'].includes(initialMode) ? initialMode : 'black',
  )
  // general 模式：待检物体英文名（如 bottle、capsule），透传给推理服务构造 prompt
  const [objectName, setObjectName] = useState('')

  // 上传文件
  const [files, setFiles] = useState<UploadFileItem[]>([])
  const [rawFiles, setRawFiles] = useState<File[]>([])

  // 示例图片数量
  const [sampleCount, setSampleCount] = useState<number>(6)

  // 运行状态
  const [queue, setQueue] = useState<QueueItem[]>([])
  const [running, setRunning] = useState(false)
  const [results, setResults] = useState<BatchImage[]>([])
  const [savedBatch, setSavedBatch] = useState<BatchRecord | null>(null)
  // 当前选中用于 Agent 追问的结果图下标（对应记录 ID）
  const [selected, setSelected] = useState<number | null>(null)

  useEffect(() => { setMounted(true) }, [])

  const modeMeta = useMemo(() => MODE_LIST.find((m) => m.key === mode)!, [mode])

  const handleFilesChange = useCallback((newFiles: UploadFileItem[], newRaw: File[]) => {
    setFiles(newFiles)
    setRawFiles(newRaw)
  }, [])

  const handleClear = useCallback(() => {
    setFiles([])
    setRawFiles([])
  }, [])

  const resetRun = useCallback(() => {
    setQueue([])
    setResults([])
    setSavedBatch(null)
    setSelected(null)
  }, [])

  /** 统一运行入口：items 中 File=上传图，null=示例图 */
  const run = useCallback(async (items: QueueItem[]) => {
    if (running || items.length === 0) return
    setSavedBatch(null)
    setResults([])
    setQueue(items)
    setRunning(true)
    try {
      const batch = await runBatchDetection(
        mode,
        items.map((it) => it.file ?? null),
        (index, res) => {
          setResults((prev) => {
            const next = [...prev]
            next[index] = res
            return next
          })
        },
        objectName,
      )
      setSavedBatch(batch)
      // 默认选中第一个异常结果用于 Agent 追问；无异常则选第一张
      const firstDefect = batch.images.findIndex((im) => im.isDefect)
      setSelected(firstDefect >= 0 ? firstDefect : batch.images.length ? 0 : null)
      // 完成反馈：全部成功 → success；有失败 → warning 并注明失败张数
      const failedCount = items.length - batch.total
      if (failedCount > 0) {
        message.warning(`检测完成：成功 ${batch.total} 张、失败 ${failedCount} 张，已存档批次 ${batch.name}`)
      } else {
        message.success(`检测完成，已保存批次 ${batch.name}`)
      }
    } catch {
      message.error('检测失败，请重试')
    } finally {
      setRunning(false)
    }
  }, [mode, running, objectName])

  /** 用上传的图片跑 */
  const handleRunFiles = useCallback(() => {
    if (rawFiles.length === 0) return
    run(rawFiles.map((f) => ({ file: f, preview: URL.createObjectURL(f) })))
  }, [rawFiles, run])

  /** 用示例图片跑 */
  const handleRunSamples = useCallback(() => {
    run(Array.from({ length: sampleCount }, () => ({})))
  }, [sampleCount, run])

  const handleRestart = useCallback(() => {
    resetRun()
    handleClear()
  }, [resetRun, handleClear])

  // 当前处理位 = 第一个还没出结果的格子（单张失败被跳过时动画也能继续推进）
  const processingIndex = queue.findIndex((_, i) => !results[i])
  const doneCount = results.filter(Boolean).length
  const defectCount = results.filter((r) => r && r.isDefect).length
  const okCount = doneCount - defectCount

  return (
    <div className={`${styles.page} ${mounted ? styles.ready : ''}`}>
      {/* 页头 */}
      <div className={styles.head}>
        <div>
          <h1 className={styles.title}>缺陷检测</h1>
          <p className={styles.subtitle}>选择检测模式，上传或选用示例图片，逐张跑权重并圈选缺陷</p>
        </div>
        <Button icon={<HistoryOutlined />} onClick={() => navigate('/records')}>
          历史批次
        </Button>
      </div>

      {/* 模式选择 */}
      <div className={styles.modeRow}>
        {MODE_LIST.map((m) => (
          <div
            key={m.key}
            className={`${styles.modeCard} ${mode === m.key ? styles.modeActive : ''}`}
            style={{ ['--mode' as string]: m.color, ['--modeSoft' as string]: m.colorSoft }}
            onClick={() => !running && setMode(m.key)}
          >
            <span className={styles.modeIndex}>{m.index}</span>
            <div className={styles.modeInfo}>
              <span className={styles.modeTitle}>{m.title}</span>
              <span className={styles.modeDesc}>{m.desc}</span>
            </div>
            <span className={styles.modeCheck}>{mode === m.key ? '当前模式' : '点击切换'}</span>
          </div>
        ))}
      </div>

      {/* general 模式：物体名输入 */}
      {mode === 'general' && (
        <div className={styles.modeRow}>
          <Input
            allowClear
            placeholder="物体英文名（可选，如 bottle、capsule、wood），留空则按通用物体判定"
            prefix={<Tag color="teal">物体名</Tag>}
            value={objectName}
            onChange={(e) => setObjectName(e.target.value)}
            disabled={running}
          />
        </div>
      )}

      {/* 上传 / 示例 */}
      <div className={styles.inputGrid}>
        <Card
          className={styles.card}
          title={<span className={styles.cardTitle}><CloudUploadOutlined /> 上传检测图片</span>}
        >
          <FileUpload
            files={files}
            uploading={running}
            onFilesChange={handleFilesChange}
            onUpload={handleRunFiles}
            onClear={handleClear}
          />
        </Card>

        {USE_MOCK && (
          <Card
            className={styles.card}
            title={<span className={styles.cardTitle}><PictureOutlined /> 快速体验（示例图片）</span>}
          >
            <div className={styles.sampleBox}>
              <p className={styles.sampleText}>
                没有手头的图片？直接调用数据集示例图片，按当前模式
                <Tag color={modeMeta.color} style={{ margin: '0 4px' }}>{modeMeta.title}</Tag>
                跑一次完整批次。
              </p>
              <div className={styles.sampleControls}>
                <span className={styles.sampleLabel}>图片数量</span>
                <Segmented
                  value={sampleCount}
                  onChange={(v) => setSampleCount(v as number)}
                  options={[4, 6, 8, 10]}
                  disabled={running}
                />
              </div>
              <Button
                type="primary"
                icon={<RocketOutlined />}
                size="large"
                block
                loading={running}
                onClick={handleRunSamples}
                className={styles.sampleBtn}
                style={{ background: `linear-gradient(135deg, ${modeMeta.color}, ${modeMeta.color}cc)` }}
              >
                {running ? '检测中...' : `用示例图片开始检测`}
              </Button>
              <p className={styles.sampleHint}>示例图片来自 Blade / Blade_yellow 数据集</p>
            </div>
          </Card>
        )}
      </div>

      {/* 结果区 */}
      {queue.length > 0 && (
        <Card
          className={styles.resultCard}
          title={
            <span className={styles.cardTitle}>
              <ExperimentOutlined /> 检测输出
              {running && (
                <span className={styles.runningBadge}>
                  正在跑权重 {Math.min(Math.max(processingIndex, 0) + 1, queue.length)}/{queue.length}
                </span>
              )}
            </span>
          }
          extra={
            !running && savedBatch ? (
              <Button icon={<ReloadOutlined />} onClick={handleRestart}>再来一批</Button>
            ) : null
          }
        >
          {/* 完成后的汇总 */}
          {!running && savedBatch && (
            <Alert
              className={styles.summary}
              type={savedBatch.defectCount > 0 ? 'warning' : 'success'}
              showIcon
              message={
                <span>
                  批次 <strong>{savedBatch.name}</strong> 已存档 · 共 {savedBatch.total} 张，
                  异常 <strong className={styles.ngText}>{savedBatch.defectCount}</strong> 张，
                  正常 <strong className={styles.okText}>{savedBatch.okCount}</strong> 张
                </span>
              }
              action={
                <Button size="small" type="primary" onClick={() => navigate('/records')}>
                  查看记录
                </Button>
              }
            />
          )}

          {/* 逐张网格 */}
          <div className={styles.grid}>
            {queue.map((item, i) => {
              const res = results[i]
              const isProcessing = running && i === processingIndex
              const isQueued = !res && !isProcessing
              return (
                <div
                  key={i}
                  className={`${styles.cell} card-stagger ${res && !running && styles.cellSelectable} ${
                    selected === i ? styles.cellSelected : ''
                  }`}
                  style={{ ['--delay' as string]: `${i * 0.05}s` }}
                  onClick={() => {
                    if (res && !running) {
                      setSelected(i)
                      // 绑定到全局智能助手（右下角），开启针对该图的追问
                      setAgentTarget({ recordId: res.id, title: `检测 #${res.id}` })
                      message.success(`已绑定「检测 #${res.id}」，可在右下角智能助手中追问`)
                    }
                  }}
                >
                  {res ? (
                    <>
                      <div className={styles.selectWrap}>
                        <DefectImage
                          src={res.resultUrl || res.imageUrl}
                          regions={res.regions}
                          isDefect={res.isDefect}
                          aspectRatio="4 / 3"
                        />
                        {selected === i && (
                          <div className={styles.selectMark}>
                            <RobotOutlined /> 问答中
                          </div>
                        )}
                      </div>
                      <div className={styles.cellInfo}>
                        <div className={styles.cellTop}>
                          <Tag color={res.isDefect ? 'error' : 'success'} className={styles.cellTag}>
                            {res.defectType}
                          </Tag>
                          <span className={styles.cellScore}>分数 {res.score.toFixed(2)}</span>
                        </div>
                        {res.isDefect && (
                          <span className={styles.cellArea}>缺陷面积 ≈ {res.area}%</span>
                        )}
                      </div>
                    </>
                  ) : (
                    <div className={`${styles.slot} ${isProcessing ? styles.slotActive : ''} ${isQueued ? styles.slotQueued : ''}`}>
                      {item.preview ? (
                        <img src={item.preview} alt="待检测" className={styles.slotImg} />
                      ) : (
                        <div className={styles.slotPlaceholder}>
                          <PictureOutlined />
                        </div>
                      )}
                      {isProcessing && (
                        <div className={styles.slotScan}>
                          <div className={styles.slotScanLine} />
                          <span className={styles.slotScanText}>权重推理中…</span>
                        </div>
                      )}
                      {isQueued && (
                        <span className={styles.slotQueueText}>{running ? '排队中' : '未完成'}</span>
                      )}
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        </Card>
      )}

      {/* 智能助手绑定提示：已选结果图 → 右下角追问 */}
      {!running && savedBatch && selected !== null && results[selected] && (
        <div className={styles.bindBar}>
          <span className={styles.bindIcon}>
            <RobotOutlined />
          </span>
          <span className={styles.bindText}>
            已选中第 <strong>{selected + 1}</strong> 张
            <Tag
              color={results[selected].isDefect ? 'error' : 'success'}
              style={{ margin: '0 6px' }}
            >
              {results[selected].defectType}
            </Tag>
            ，已绑定到智能助手。点击列表中的图片可切换追问对象。
          </span>
          <Button type="primary" icon={<RobotOutlined />} onClick={() => openAgent()}>
            去智能助手追问
          </Button>
        </div>
      )}
    </div>
  )
}
