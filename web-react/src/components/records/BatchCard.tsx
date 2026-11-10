import { Tag } from 'antd'
import { ArrowRightOutlined, PictureOutlined } from '@ant-design/icons'
import { MODES } from '@/mock/modes'
import type { BatchRecord } from '@/types'
import styles from './BatchCard.module.scss'

interface Props {
  batch: BatchRecord
  index?: number
  onOpen: (batch: BatchRecord) => void
}

/** 批次摘要卡片：模式 / 时间 / OK-NG 统计 / 缩略图预览 */
export default function BatchCard({ batch, index = 0, onOpen }: Props) {
  const mode = MODES[batch.mode]
  const previews = batch.images.slice(0, 4)
  const time = new Date(batch.createdAt).toLocaleString('zh-CN', {
    month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit',
  })

  return (
    <div
      className={`${styles.card} card-stagger`}
      style={{ ['--delay' as string]: `${index * 0.06}s`, ['--mode' as string]: mode.color }}
      onClick={() => onOpen(batch)}
    >
      {/* 头部 */}
      <div className={styles.head}>
        <span className={styles.modeDot} />
        <span className={styles.name}>{batch.name}</span>
        <Tag color={mode.color} className={styles.modeTag}>
          {batch.mode === 'black' ? '黑涂层' : batch.mode === 'yellow' ? '黄涂层' : '通用物体'}
        </Tag>
      </div>
      <div className={styles.time}>{time}</div>

      {/* 缩略图 */}
      <div className={styles.thumbs}>
        {previews.map((img) => (
          <div key={img.id} className={styles.thumb}>
            <img src={img.imageUrl} alt="样图" loading="lazy" />
            {img.isDefect && <span className={styles.thumbDot} />}
          </div>
        ))}
        {batch.total > previews.length && (
          <div className={styles.thumbMore}>+{batch.total - previews.length}</div>
        )}
      </div>

      {/* 统计 */}
      <div className={styles.stats}>
        <div className={styles.stat}>
          <PictureOutlined />
          <span>{batch.total} 张</span>
        </div>
        <div className={`${styles.stat} ${styles.ng}`}>
          <i className={styles.dotNg} />
          <span>异常 {batch.defectCount}</span>
        </div>
        <div className={`${styles.stat} ${styles.ok}`}>
          <i className={styles.dotOk} />
          <span>正常 {batch.okCount}</span>
        </div>
      </div>

      {/* 底部 */}
      <div className={styles.foot}>
        <span className={styles.avgScore}>平均异常分 {batch.avgScore.toFixed(2)}</span>
        <span className={styles.openLink}>
          查看输出照片 <ArrowRightOutlined />
        </span>
      </div>
    </div>
  )
}
