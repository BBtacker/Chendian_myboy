import { useState } from 'react'
import { Drawer, Modal, Tag, Descriptions, Empty } from 'antd'
import { MODES } from '@/mock/modes'
import DefectImage from '@/components/detection/DefectImage'
import type { BatchImage, BatchRecord } from '@/types'
import styles from './BatchGallery.module.scss'

interface Props {
  batch: BatchRecord | null
  open: boolean
  onClose: () => void
}

/** 批次详情抽屉：浏览该批所有跑完权重的输出照片（缺陷定位图） */
export default function BatchGallery({ batch, open, onClose }: Props) {
  const [preview, setPreview] = useState<BatchImage | null>(null)

  if (!batch) return null
  const mode = MODES[batch.mode]

  return (
    <>
      <Drawer
        open={open}
        onClose={onClose}
        width="min(860px, 100%)"
        title={
          <div className={styles.drawerHead}>
            <span className={styles.modeDot} style={{ background: mode.color }} />
            <span className={styles.drawerTitle}>{batch.name}</span>
            <Tag color={mode.color}>{mode.title}</Tag>
          </div>
        }
      >
        {/* 汇总 */}
        <div className={styles.meta}>
          <div className={styles.metaItem}>
            <span className={styles.metaLabel}>检测时间</span>
            <span className={styles.metaValue}>{new Date(batch.createdAt).toLocaleString('zh-CN')}</span>
          </div>
          <div className={styles.metaItem}>
            <span className={styles.metaLabel}>图片总数</span>
            <span className={styles.metaValue}>{batch.total}</span>
          </div>
          <div className={styles.metaItem}>
            <span className={styles.metaLabel}>异常</span>
            <span className={`${styles.metaValue} ${styles.ng}`}>{batch.defectCount}</span>
          </div>
          <div className={styles.metaItem}>
            <span className={styles.metaLabel}>正常</span>
            <span className={`${styles.metaValue} ${styles.ok}`}>{batch.okCount}</span>
          </div>
          <div className={styles.metaItem}>
            <span className={styles.metaLabel}>平均异常分</span>
            <span className={styles.metaValue}>{batch.avgScore.toFixed(2)}</span>
          </div>
        </div>

        {/* 输出照片网格 */}
        {batch.images.length === 0 ? (
          <Empty description="本批次暂无输出照片" />
        ) : (
          <div className={styles.grid}>
            {batch.images.map((img, i) => (
              <div
                key={img.id}
                className={`${styles.cell} card-stagger`}
                style={{ ['--delay' as string]: `${Math.min(i, 12) * 0.04}s` }}
                onClick={() => setPreview(img)}
              >
                <DefectImage
                  src={img.imageUrl}
                  regions={img.regions}
                  isDefect={img.isDefect}
                  aspectRatio="4 / 3"
                />
                <div className={styles.cellInfo}>
                  <Tag color={img.isDefect ? 'error' : 'success'} className={styles.cellTag}>
                    {img.defectType}
                  </Tag>
                  <span className={styles.cellScore}>{img.score.toFixed(2)}</span>
                </div>
              </div>
            ))}
          </div>
        )}
      </Drawer>

      {/* 大图预览 */}
      <Modal
        open={!!preview}
        onCancel={() => setPreview(null)}
        footer={null}
        width="min(720px, 92vw)"
        centered
        className={styles.previewModal}
      >
        {preview && (
          <div className={styles.previewBody}>
            <DefectImage
              src={preview.imageUrl}
              regions={preview.regions}
              isDefect={preview.isDefect}
              aspectRatio="4 / 3"
            />
            <Descriptions
              className={styles.previewDesc}
              column={2}
              size="small"
              items={[
                { key: '1', label: '检测结果', children: (
                  <Tag color={preview.isDefect ? 'error' : 'success'}>{preview.defectType}</Tag>
                ) },
                { key: '2', label: '异常分数', children: preview.score.toFixed(3) },
                { key: '3', label: '缺陷区域数', children: preview.regions.length },
                { key: '4', label: '缺陷面积', children: preview.isDefect ? `≈ ${preview.area}%` : '—' },
              ]}
            />
          </div>
        )}
      </Modal>
    </>
  )
}
