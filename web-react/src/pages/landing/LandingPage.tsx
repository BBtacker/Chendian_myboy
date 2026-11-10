import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Button } from 'antd'
import {
  ArrowRightOutlined,
  ScanOutlined,
  ThunderboltOutlined,
  DeploymentUnitOutlined,
  SafetyCertificateOutlined,
  HistoryOutlined,
  MobileOutlined,
  CheckCircleFilled,
  DatabaseOutlined,
} from '@ant-design/icons'
import { MODE_LIST } from '@/mock/modes'
import CountUp from '@/components/landing/CountUp'
import { useInView } from '@/hooks/useInView'
import { useParallax } from '@/hooks/useParallax'
import styles from './LandingPage.module.scss'

// 真实 MoE 模型推理产物图（Blade_yellow 数据集，红掩码为模型分割结果）
const HERO_IMG = '/samples/moe-result-hero.png'

const CAPABILITIES = [
  {
    icon: <ScanOutlined />,
    title: '缺陷定位',
    desc: '基于 MoECLIP 异常检测权重，对刀片与通用物体表面缺陷自动圈选定位，直观标注异常区域。',
  },
  {
    icon: <DeploymentUnitOutlined />,
    title: '三种检测模式',
    desc: '黑色、黄色数控刀片涂层检测与通用物体检测三套独立通道，按批次自由切换，贴合产线工艺。',
  },
  {
    icon: <HistoryOutlined />,
    title: '批次留痕',
    desc: '每次检测自动归档为一个批次，完整保存跑完权重后的全部输出照片，随时回溯。',
  },
  {
    icon: <MobileOutlined />,
    title: '多端适配',
    desc: '响应式布局，桌面工控机与移动平板均可流畅操作，检测不受设备限制。',
  },
]

const STEPS = [
  { icon: <DatabaseOutlined />, title: '上传 / 拍照', desc: '上传检测图片或现场拍照，组成一个检测批次。' },
  { icon: <ThunderboltOutlined />, title: '逐张跑权重', desc: '系统对批次内每张图片执行 MoECLIP 权重推理。' },
  { icon: <CheckCircleFilled />, title: '输出并存档', desc: '生成缺陷定位图并归档，形成可回溯的检测记录。' },
]

export default function LandingPage() {
  const navigate = useNavigate()
  const [mounted, setMounted] = useState(false)
  const parallaxRef = useParallax<HTMLDivElement>()

  const capView = useInView<HTMLDivElement>()
  const modeView = useInView<HTMLDivElement>()
  const stepView = useInView<HTMLDivElement>()

  // 主视觉 3D 倾斜 + 缺陷放大镜交互
  const vizRef = useRef<HTMLDivElement>(null)
  const heroImgRef = useRef<HTMLImageElement>(null)
  const lensRef = useRef<HTMLDivElement>(null)
  const [lensOn, setLensOn] = useState(false)

  // 随指针移动做 3D 倾斜
  const onTilt = (e: React.PointerEvent) => {
    const el = vizRef.current
    if (!el) return
    const r = el.getBoundingClientRect()
    if (r.width === 0 || r.height === 0) return
    const px = (e.clientX - r.left) / r.width - 0.5
    const py = (e.clientY - r.top) / r.height - 0.5
    el.style.setProperty('--tiltX', `${(py * -12).toFixed(2)}deg`)
    el.style.setProperty('--tiltY', `${(px * 12).toFixed(2)}deg`)
  }
  const resetTilt = () => {
    vizRef.current?.style.setProperty('--tiltX', '0deg')
    vizRef.current?.style.setProperty('--tiltY', '0deg')
  }

  // 放大镜跟随指针
  const moveLens = (e: React.PointerEvent) => {
    const img = heroImgRef.current
    const lens = lensRef.current
    if (!img || !lens) return
    const r = img.getBoundingClientRect()
    const cx = Math.min(Math.max(e.clientX - r.left, 0), r.width)
    const cy = Math.min(Math.max(e.clientY - r.top, 0), r.height)
    const HALF = 84 // 放大镜半径（168/2），用于将缩放焦点对中
    const scale = 2.4
    lens.style.left = `${cx}px`
    lens.style.top = `${cy}px`
    lens.style.backgroundImage = `url("${HERO_IMG}")`
    lens.style.backgroundSize = `${r.width * scale}px ${r.height * scale}px`
    lens.style.backgroundPosition = `${(-cx * scale + HALF).toFixed(1)}px ${(-cy * scale + HALF).toFixed(1)}px`
  }

  useEffect(() => { setMounted(true) }, [])

  const enter = () => navigate('/detect')

  return (
    <div className={`${styles.page} ${mounted ? styles.ready : ''}`} ref={parallaxRef}>
      {/* ======= 导航 ======= */}
      <nav className={styles.nav}>
        <div className={styles.navInner}>
          <div className={styles.brand} onClick={() => navigate('/')}>
            <span className={styles.brandMark}>
              <ScanOutlined />
            </span>
            <span className={styles.brandText}>
              BCDD<span className={styles.brandDot}>.</span>
            </span>
          </div>
          <div className={styles.navLinks}>
            <a href="#capability" className={styles.navLink}>能力</a>
            <a href="#modes" className={styles.navLink}>检测模式</a>
            <a href="#flow" className={styles.navLink}>流程</a>
          </div>
          <Button type="primary" className={styles.navCta} onClick={enter}>
            进入系统 <ArrowRightOutlined />
          </Button>
        </div>
      </nav>

      {/* ======= Hero ======= */}
      <header className={styles.hero}>
        {/* 背景层（视差位移在 layer 上，旋转/浮动动画在子元素上，避免 transform 冲突） */}
        <div className={styles.heroBg}>
          <div className={styles.heroGrid} />
          <div className={styles.layer} data-speed="0.6"><div className={`${styles.orb} ${styles.orbA}`} /></div>
          <div className={styles.layer} data-speed="-0.4"><div className={`${styles.orb} ${styles.orbB}`} /></div>
          <div className={styles.layer} data-speed="0.3"><div className={`${styles.ring} ${styles.ringA}`} /></div>
          <div className={styles.layer} data-speed="-0.5"><div className={`${styles.ring} ${styles.ringB}`} /></div>
          <div className={styles.beam} />
        </div>

        <div className={styles.heroInner}>
          {/* 左侧文案：突出 BCDD 项目名，精简介绍 */}
          <div className={styles.heroText}>
            <span className={styles.heroBadge}>
              <span className={styles.heroBadgeDot} />
              MoECLIP · 智能缺陷检测
            </span>
            <h1 className={styles.heroMark} aria-label="BCDD">
              <span className={styles.heroMarkBase}>BCDD</span>
              <span className={styles.heroMarkRep} aria-hidden="true">BCDD</span>
            </h1>
            <p className={styles.heroTagline}>刀片涂层与通用物体缺陷智能检测系统</p>
            <p className={styles.heroSub}>
              上传图片 → 权重推理 → 圈出缺陷 → 批次留痕，一步完成。
            </p>
            <div className={styles.heroActions}>
              <Button type="primary" size="large" className={styles.primaryBtn} onClick={enter}>
                立即开始检测 <ArrowRightOutlined />
              </Button>
              <Button size="large" className={styles.ghostBtn} onClick={() => navigate('/records')}>
                查看历史批次
              </Button>
            </div>
          </div>

          {/* 右侧视觉：真实检测结果图（含红框缺陷标注） */}
          <div
            className={styles.heroVisual}
            ref={vizRef}
            onPointerMove={onTilt}
            onPointerLeave={resetTilt}
            style={{ ['--tiltX' as string]: '0deg', ['--tiltY' as string]: '0deg' }}
          >
            <div className={styles.device}>
              <div className={styles.deviceHead}>
                <span className={styles.deviceDot} />
                <span className={styles.deviceDot} />
                <span className={styles.deviceDot} />
                <span className={styles.deviceTitle}>detect_result.png · MoECLIP</span>
              </div>
              <div className={styles.deviceBody}
                onPointerEnter={() => setLensOn(true)}
                onPointerLeave={() => setLensOn(false)}
                onPointerMove={moveLens}
              >
                <div className={styles.heroImgWrap}>
                  <img ref={heroImgRef} className={styles.heroImg} src={HERO_IMG} alt="缺陷检测结果：红色框标注异常区域" />
                  <div className={styles.scanBeam} />
                  <div className={`${styles.lens} ${lensOn ? styles.lensOn : ''}`} ref={lensRef} />
                </div>
              </div>
            </div>

            <div className={`${styles.floatChip} ${styles.floatChip1}`}>
              <SafetyCertificateOutlined />
              <div>
                <strong>已圈选 1 处异常</strong>
                <span>红色框定位缺陷区域</span>
              </div>
            </div>
            <div className={`${styles.floatChip} ${styles.floatChip2}`}>
              <ThunderboltOutlined />
              <div>
                <strong>权重推理 96.4%</strong>
                <span>MoECLIP 异常检测</span>
              </div>
            </div>
          </div>
        </div>

        {/* 滚动提示 */}
        <div className={styles.scrollHint}>
          <span className={styles.scrollMouse}><span className={styles.scrollWheel} /></span>
          <span>向下滚动探索</span>
        </div>
      </header>

      {/* ======= 跑马灯 ======= */}
      <div className={styles.marquee}>
        <div className={styles.marqueeTrack}>
          {Array.from({ length: 2 }).map((_, dup) => (
            <div className={styles.marqueeGroup} key={dup}>
              {['划痕', '涂层剥落', '气泡', '裂纹', '发黄', '色差', '斑点', '污渍'].map((t) => (
                <span className={styles.marqueeItem} key={t}>
                  <i className={styles.marqueeDot} /> {t}检测
                </span>
              ))}
            </div>
          ))}
        </div>
      </div>

      {/* ======= 能力 ======= */}
      <section className={styles.section} id="capability">
        <div className={`${styles.sectionInner} ${capView.inView ? styles.show : ''}`} ref={capView.ref}>
          <div className={styles.sectionHead}>
            <span className={styles.sectionTag}>CORE CAPABILITIES</span>
            <h2 className={styles.sectionTitle}>为精密工业质检而生</h2>
            <p className={styles.sectionSub}>四个核心能力，覆盖从图像到留痕的完整检测链路</p>
          </div>
          <div className={styles.capGrid}>
            {CAPABILITIES.map((c, i) => (
              <div className={styles.capCard} key={c.title} style={{ transitionDelay: `${i * 90}ms` }}>
                <span className={styles.capIcon}>{c.icon}</span>
                <h3 className={styles.capTitle}>{c.title}</h3>
                <p className={styles.capDesc}>{c.desc}</p>
                <span className={styles.capLine} />
              </div>
            ))}
          </div>
        </div>
      </section>

      {/* ======= 双模式 ======= */}
      <section className={`${styles.section} ${styles.sectionAlt}`} id="modes">
        <div className={`${styles.sectionInner} ${modeView.inView ? styles.show : ''}`} ref={modeView.ref}>
          <div className={styles.sectionHead}>
            <span className={styles.sectionTag}>DETECTION MODES</span>
            <h2 className={styles.sectionTitle}>三种检测模式</h2>
            <p className={styles.sectionSub}>选择对应产线的检测模式，开始一次批次检测</p>
          </div>
          <div className={styles.modeGrid}>
            {MODE_LIST.map((m) => (
              <div
                className={styles.modeCard}
                key={m.key}
                style={{ ['--mode' as string]: m.color, ['--modeSoft' as string]: m.colorSoft }}
                onClick={() => navigate(`/detect?mode=${m.key}`)}
              >
                <div className={styles.modeGlow} />
                <span className={styles.modeIndex}>{m.index}</span>
                <h3 className={styles.modeTitle}>{m.title}</h3>
                <p className={styles.modeSubtitle}>{m.subtitle}</p>
                <p className={styles.modeDesc}>{m.desc}</p>
                <span className={styles.modeCta}>
                  进入该模式 <ArrowRightOutlined />
                </span>
              </div>
            ))}
          </div>
        </div>
      </section>

      {/* ======= 统计带 ======= */}
      <section className={styles.statsBand}>
        <div className={styles.statsInner}>
          <div className={styles.stat}>
            <span className={styles.statNum}><CountUp end={98.6} decimals={1} suffix="%" /></span>
            <span className={styles.statLabel}>缺陷检出率</span>
          </div>
          <div className={styles.stat}>
            <span className={styles.statNum}><CountUp end={118} suffix="+" /></span>
            <span className={styles.statLabel}>覆盖缺陷类型图样</span>
          </div>
          <div className={styles.stat}>
            <span className={styles.statNum}><CountUp end={3} /></span>
            <span className={styles.statLabel}>检测模式</span>
          </div>
          <div className={styles.stat}>
            <span className={styles.statNum}><CountUp end={100} suffix="%" /></span>
            <span className={styles.statLabel}>批次留痕可回溯</span>
          </div>
        </div>
      </section>

      {/* ======= 流程 ======= */}
      <section className={styles.section} id="flow">
        <div className={`${styles.sectionInner} ${stepView.inView ? styles.show : ''}`} ref={stepView.ref}>
          <div className={styles.sectionHead}>
            <span className={styles.sectionTag}>WORKFLOW</span>
            <h2 className={styles.sectionTitle}>三步完成一次批次检测</h2>
          </div>
          <div className={styles.stepRow}>
            {STEPS.map((s, i) => (
              <div className={styles.stepCard} key={s.title} style={{ transitionDelay: `${i * 120}ms` }}>
                <span className={styles.stepNum}>{String(i + 1).padStart(2, '0')}</span>
                <span className={styles.stepIcon}>{s.icon}</span>
                <h3 className={styles.stepTitle}>{s.title}</h3>
                <p className={styles.stepDesc}>{s.desc}</p>
                {i < STEPS.length - 1 && <span className={styles.stepArrow}><ArrowRightOutlined /></span>}
              </div>
            ))}
          </div>
        </div>
      </section>

      {/* ======= CTA ======= */}
      <section className={styles.cta}>
        <div className={styles.ctaInner}>
          <div className={styles.ctaOrb} />
          <h2 className={styles.ctaTitle}>现在开始，让质检更智能</h2>
          <p className={styles.ctaSub}>选择检测模式，上传第一批图片，立即体验权重推理与批次留痕。</p>
          <Button type="primary" size="large" className={styles.ctaBtn} onClick={enter}>
            进入检测工作台 <ArrowRightOutlined />
          </Button>
        </div>
      </section>

      {/* ======= 页脚 ======= */}
      <footer className={styles.footer}>
        <div className={styles.footerInner}>
          <div className={styles.footerBrand}>
            <span className={styles.brandMark}><ScanOutlined /></span>
            <span>BCDD · Blade Coating Defect Detection</span>
          </div>
          <p className={styles.footerNote}>刀片涂层与通用物体缺陷智能检测系统 · 校企合作项目</p>
        </div>
      </footer>
    </div>
  )
}
