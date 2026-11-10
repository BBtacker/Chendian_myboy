import { useCallback, useEffect, useMemo, useState } from 'react'
import { Button, Card, Empty, Input, Segmented, Spin, Tag, Modal, Popconfirm, Upload, App } from 'antd'
import {
  SearchOutlined, ReloadOutlined, PlusOutlined, DeleteOutlined, DownloadOutlined, EyeOutlined, UploadOutlined,
} from '@ant-design/icons'
import type { UploadFile as AntUploadFile } from 'antd'
import { getRecords, deleteRecord, createRecord, getSimilarCases } from '@/api/records'
import type { SimilarCase } from '@/api/records'
import { defectLabel } from '@/utils/defectMeta'
import type { DetectionResult } from '@/types'
import styles from './RecordsPage.module.scss'

type ResultFilter = 'all' | 'ok' | 'ng'

export default function RecordsPage() {
  const { message } = App.useApp()
  const [mounted, setMounted] = useState(false)
  const [records, setRecords] = useState<DetectionResult[]>([])
  const [loading, setLoading] = useState(true)
  const [resultFilter, setResultFilter] = useState<ResultFilter>('all')
  const [keyword, setKeyword] = useState('')

  // 预览
  const [preview, setPreview] = useState<DetectionResult | null>(null)
  const [previewTab, setPreviewTab] = useState<'result' | 'original'>('result')

  // 相似缺陷案例（打开预览时懒加载；降级安全：服务不可用只提示不阻塞）
  const [similar, setSimilar] = useState<SimilarCase[]>([])
  const [similarLoading, setSimilarLoading] = useState(false)
  const [similarUnavailable, setSimilarUnavailable] = useState(false)

  // 添加记录
  const [addOpen, setAddOpen] = useState(false)
  const [fileList, setFileList] = useState<AntUploadFile[]>([])
  const [adding, setAdding] = useState(false)

  useEffect(() => { setMounted(true) }, [])

  // 打开预览时懒加载相似缺陷案例（点击缩略图可跳转到对应记录）
  useEffect(() => {
    if (!preview) return
    let cancelled = false
    setSimilar([])
    setSimilarUnavailable(false)
    setSimilarLoading(true)
    getSimilarCases(preview.id, 4)
      .then((list) => { if (!cancelled) setSimilar(list || []) })
      .catch(() => { if (!cancelled) setSimilarUnavailable(true) })
      .finally(() => { if (!cancelled) setSimilarLoading(false) })
    return () => { cancelled = true }
  }, [preview?.id])

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const list = await getRecords()
      setRecords(list || [])
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => { load() }, [load])

  const filtered = useMemo(() => {
    return records.filter((r) => {
      if (resultFilter !== 'all' && r.result !== resultFilter) return false
      if (keyword) {
        const kw = keyword.toLowerCase()
        if (!String(r.id).includes(kw) && !(r.description || '').toLowerCase().includes(kw)) return false
      }
      return true
    })
  }, [records, resultFilter, keyword])

  const summary = useMemo(() => {
    const totalNg = records.filter((r) => r.result === 'ng').length
    return { total: records.length, totalNg, totalOk: records.length - totalNg }
  }, [records])

  const handleDelete = async (r: DetectionResult) => {
    try {
      await deleteRecord(r.id)
      message.success('记录已删除')
      load()
    } catch {
      message.error('删除失败')
    }
  }

  const handleDownload = (url: string, name: string) => {
    const a = document.createElement('a')
    a.href = url
    a.download = name
    a.target = '_blank'
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
  }

  const handleAdd = async () => {
    if (fileList.length === 0) {
      message.warning('请先选择图片')
      return
    }
    const file = fileList[0].originFileObj as File
    setAdding(true)
    try {
      await createRecord(file, 'black')
      message.success('检测完成，已加入记录')
      setAddOpen(false)
      setFileList([])
      load()
    } catch {
      message.error('检测失败')
    } finally {
      setAdding(false)
    }
  }

  return (
    <div className={`${styles.page} ${mounted ? styles.ready : ''}`}>
      {/* 页头 */}
      <div className={styles.head}>
        <div>
          <h1 className={styles.title}>记录查询</h1>
          <p className={styles.subtitle}>所有检测记录（MoECLIP 真实推理），支持新增、删除与图片下载</p>
        </div>
        <div style={{ display: 'flex', gap: 10 }}>
          <Button icon={<ReloadOutlined />} onClick={load} loading={loading}>刷新</Button>
          <Button type="primary" icon={<PlusOutlined />} onClick={() => setAddOpen(true)}>添加记录</Button>
        </div>
      </div>

      {/* 汇总统计 */}
      <div className={styles.statRow}>
        <Card className={styles.statCard} bordered={false}>
          <span className={styles.statNum}>{summary.total}</span>
          <span className={styles.statLabel}>累计记录</span>
        </Card>
        <Card className={styles.statCard} bordered={false}>
          <span className={`${styles.statNum} ${styles.ng}`}>{summary.totalNg}</span>
          <span className={styles.statLabel}>检出异常</span>
        </Card>
        <Card className={styles.statCard} bordered={false}>
          <span className={styles.statNum}>{summary.totalOk}</span>
          <span className={styles.statLabel}>正常</span>
        </Card>
      </div>

      {/* 筛选栏 */}
      <div className={styles.filterBar}>
        <Segmented
          value={resultFilter}
          onChange={(v) => setResultFilter(v as ResultFilter)}
          options={[
            { label: '全部', value: 'all' },
            { label: '异常 (ng)', value: 'ng' },
            { label: '正常 (ok)', value: 'ok' },
          ]}
        />
        <Input
          className={styles.search}
          prefix={<SearchOutlined style={{ color: '#94a3b8' }} />}
          placeholder="搜索记录 ID 或描述"
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          allowClear
        />
      </div>

      {/* 记录网格 */}
      {loading ? (
        <div className={styles.loading}><Spin size="large" /><p>加载记录数据…</p></div>
      ) : filtered.length === 0 ? (
        <Card className={styles.emptyCard} bordered={false}>
          <Empty
            image={<SearchOutlined style={{ fontSize: 44, color: '#cbd5e1' }} />}
            description={records.length === 0 ? '暂无检测记录，点击右上角「添加记录」开始检测' : '没有符合条件的记录'}
          />
        </Card>
      ) : (
        <div className={styles.grid}>
          {filtered.map((r, i) => (
            <Card
              key={r.id}
              className={styles.recordCard}
              bordered={false}
              style={{ animationDelay: `${i * 0.05}s` }}
              cover={
                <div className={styles.recordImg} onClick={() => { setPreview(r); setPreviewTab('result') }}>
                  <img src={r.result === 'ng' && r.result_image_url ? r.result_image_url : r.image_url} alt="检测图" loading="lazy" />
                  <Tag color={r.result === 'ng' ? 'error' : 'success'} className={styles.recordBadge}>
                    {r.result === 'ng' ? '异常' : '正常'}
                  </Tag>
                </div>
              }
              actions={[
                <span key="view" onClick={() => { setPreview(r); setPreviewTab('result') }}><EyeOutlined /> 查看</span>,
                <span key="dl" onClick={() => handleDownload(r.image_url, `record_${r.id}_original.png`)}><DownloadOutlined /> 原图</span>,
                r.result_image_url
                  ? <span key="dlr" onClick={() => handleDownload(r.result_image_url, `record_${r.id}_result.png`)}><DownloadOutlined /> 标注图</span>
                  : <span key="dlr" style={{ color: '#cbd5e1' }}><DownloadOutlined disabled /> 标注图</span>,
                <Popconfirm key="del" title="确认删除该记录？" onConfirm={() => handleDelete(r)}>
                  <span style={{ color: '#dc2626' }}><DeleteOutlined /> 删除</span>
                </Popconfirm>,
              ]}
            >
              <div className={styles.recordMeta}>
                <span className={styles.recordId}>记录 #{r.id}</span>
                <span className={styles.recordTime}>{r.created_at}</span>
              </div>
              <div className={styles.recordDesc}>
                {r.result === 'ng'
                  ? <>
                      <Tag color="error">{defectLabel(r.defect_type, '缺陷')}</Tag>
                      <span>置信度 {(r.confidence * 100).toFixed(1)}% · 面积 {r.defect_area}%</span>
                    </>
                  : <span style={{ color: '#059669' }}>涂层完好</span>}
              </div>
            </Card>
          ))}
        </div>
      )}

      {/* 大图预览 */}
      <Modal
        open={!!preview}
        onCancel={() => setPreview(null)}
        footer={null}
        width="min(720px, 92vw)"
        centered
      >
        {preview && (
          <div>
            <div style={{ display: 'flex', gap: 8, marginBottom: 12 }}>
              <Segmented
                value={previewTab}
                onChange={(v) => setPreviewTab(v as 'result' | 'original')}
                options={[
                  { label: '标注图', value: 'result' },
                  { label: '原图', value: 'original' },
                ]}
              />
              <Button
                size="small"
                icon={<DownloadOutlined />}
                onClick={() => handleDownload(
                  previewTab === 'result' && preview.result_image_url ? preview.result_image_url : preview.image_url,
                  `record_${preview.id}_${previewTab}.png`,
                )}
              >下载</Button>
            </div>
            <img
              src={previewTab === 'result' && preview.result_image_url ? preview.result_image_url : preview.image_url}
              alt="预览"
              style={{ width: '100%', borderRadius: 10 }}
            />
            <div style={{ marginTop: 12, color: '#64748b', fontSize: 13 }}>
              {preview.description || `记录 #${preview.id} · ${preview.result === 'ng' ? '检出缺陷' : '正常'}`}
            </div>

            {/* 相似缺陷案例（Milvus 向量检索，懒加载 + 降级） */}
            <div style={{ marginTop: 20, borderTop: '1px solid #f1f5f9', paddingTop: 14 }}>
              <div style={{ fontSize: 13, fontWeight: 600, color: '#334155', marginBottom: 10 }}>
                相似缺陷案例
              </div>
              {similarLoading ? (
                <div style={{ display: 'flex', gap: 10 }}>
                  {[0, 1, 2, 3].map((i) => (
                    <div key={i} style={{
                      width: 96, height: 84, borderRadius: 8,
                      background: 'linear-gradient(90deg,#f1f5f9 25%,#e2e8f0 50%,#f1f5f9 75%)',
                      backgroundSize: '200% 100%', animation: 'bcddShimmer 1.2s infinite',
                    }} />
                  ))}
                </div>
              ) : similarUnavailable ? (
                <div style={{ fontSize: 12, color: '#94a3b8' }}>向量检索服务不可用（Milvus 未就绪），不影响检测功能</div>
              ) : similar.length === 0 ? (
                <div style={{ fontSize: 12, color: '#94a3b8' }}>暂无相似案例（该区域的案例库还在积累中）</div>
              ) : (
                <div style={{ display: 'flex', gap: 10, flexWrap: 'wrap' }}>
                  {similar.map((s) => (
                    <div
                      key={s.record.id}
                      onClick={() => { setPreview(s.record); setPreviewTab('result') }}
                      style={{ width: 96, cursor: 'pointer' }}
                    >
                      <img
                        src={s.record.result === 'ng' && s.record.result_image_url ? s.record.result_image_url : s.record.image_url}
                        alt={`记录 #${s.record.id}`}
                        loading="lazy"
                        style={{ width: 96, height: 72, objectFit: 'cover', borderRadius: 8, border: '1px solid #e2e8f0' }}
                      />
                      <div style={{ fontSize: 11, color: '#64748b', marginTop: 4, display: 'flex', justifyContent: 'space-between' }}>
                        <span>#{s.record.id}</span>
                        <span style={{ color: s.score > 0.9 ? '#059669' : '#2563eb', fontWeight: 600 }}>
                          {(s.score * 100).toFixed(1)}%
                        </span>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        )}
      </Modal>

      {/* 添加记录：上传图片直接检测入库 */}
      <Modal
        open={addOpen}
        onCancel={() => { setAddOpen(false); setFileList([]) }}
        title="添加检测记录"
        okText="检测并入库"
        confirmLoading={adding}
        onOk={handleAdd}
      >
        <Upload.Dragger
          accept="image/*"
          maxCount={1}
          fileList={fileList}
          beforeUpload={() => false}
          onChange={({ fileList: fl }) => setFileList(fl.slice(-1))}
        >
          <p className="ant-upload-drag-icon"><UploadOutlined /></p>
          <p className="ant-upload-text">点击或拖拽刀片图片到此处</p>
          <p className="ant-upload-hint">上传后将调用 MoECLIP 真实权重检测，结果自动加入记录</p>
        </Upload.Dragger>
      </Modal>
    </div>
  )
}