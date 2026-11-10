import { useState } from 'react'
import { CheckCircleFilled, WarningFilled } from '@ant-design/icons'
import type { DefectRegion } from '@/types'
import styles from './DefectImage.module.scss'

interface Props {
  src: string
  regions?: DefectRegion[]
  isDefect?: boolean
  /** 是否显示角标（正常/异常） */
  showBadge?: boolean
  /** 圆是否带脉冲动画 */
  animate?: boolean
  aspectRatio?: string
}

/**
 * 缺陷定位图：在原始刀片图上叠加「画圈」标记异常区域
 * （对应模型「图片 → 权重 → 画圈图片」的输出形式）
 */
export default function DefectImage({
  src,
  regions = [],
  isDefect,
  showBadge = true,
  animate = true,
  aspectRatio = '4 / 3',
}: Props) {
  const [loaded, setLoaded] = useState(false)
  const defect = isDefect ?? regions.length > 0

  return (
    <div className={styles.frame} style={{ aspectRatio }}>
      <img
        src={src}
        alt="检测图"
        className={`${styles.img} ${loaded ? styles.loaded : ''}`}
        onLoad={() => setLoaded(true)}
        draggable={false}
      />

      {/* 缺陷圈标记 */}
      {defect && regions.length > 0 && (
        <svg className={styles.overlay} viewBox="0 0 100 100" preserveAspectRatio="none">
          {regions.map((rg, i) => (
            <g key={i}>
              {/* 外圈 */}
              <circle
                cx={rg.cx * 100}
                cy={rg.cy * 100}
                r={rg.r * 100}
                className={`${styles.circle} ${animate ? styles.pulse : ''}`}
                style={{ animationDelay: `${i * 0.25}s` }}
                vectorEffect="non-scaling-stroke"
              />
              {/* 中心点 */}
              <circle
                cx={rg.cx * 100}
                cy={rg.cy * 100}
                r={1.4}
                className={styles.dot}
                vectorEffect="non-scaling-stroke"
              />
            </g>
          ))}
        </svg>
      )}

      {/* 角标 */}
      {showBadge && (
        <div className={`${styles.badge} ${defect ? styles.badgeDefect : styles.badgeOk}`}>
          {defect ? <WarningFilled /> : <CheckCircleFilled />}
          <span>{defect ? '异常' : '正常'}</span>
        </div>
      )}
    </div>
  )
}
