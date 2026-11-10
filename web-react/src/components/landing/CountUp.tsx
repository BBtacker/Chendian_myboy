import { useEffect, useState } from 'react'
import { useInView } from '@/hooks/useInView'

interface Props {
  end: number
  duration?: number
  decimals?: number
  suffix?: string
  prefix?: string
}

/** 数字滚动（进入视口后从 0 递增到 end） */
export default function CountUp({ end, duration = 1600, decimals = 0, suffix = '', prefix = '' }: Props) {
  const { ref, inView } = useInView<HTMLSpanElement>()
  const [value, setValue] = useState(0)

  useEffect(() => {
    if (!inView) return
    let raf = 0
    const start = performance.now()
    const tick = (now: number) => {
      const t = Math.min(1, (now - start) / duration)
      // easeOutCubic
      const eased = 1 - Math.pow(1 - t, 3)
      setValue(end * eased)
      if (t < 1) raf = requestAnimationFrame(tick)
    }
    raf = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(raf)
  }, [inView, end, duration])

  return (
    <span ref={ref}>
      {prefix}
      {value.toFixed(decimals)}
      {suffix}
    </span>
  )
}
