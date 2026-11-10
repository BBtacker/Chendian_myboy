import { useEffect, useRef, useState } from 'react'

/**
 * 元素进入视口检测（用于滚动入场动画 / 数字滚动触发）
 * once=true 时只触发一次
 */
export function useInView<T extends HTMLElement = HTMLDivElement>(
  options?: IntersectionObserverInit,
  once = true,
) {
  const ref = useRef<T>(null)
  const [inView, setInView] = useState(false)

  useEffect(() => {
    const el = ref.current
    if (!el) return
    const ob = new IntersectionObserver(
      (entries) => {
        entries.forEach((entry) => {
          if (entry.isIntersecting) {
            setInView(true)
            if (once) ob.unobserve(entry.target)
          } else if (!once) {
            setInView(false)
          }
        })
      },
      { threshold: 0.18, ...options },
    )
    ob.observe(el)
    return () => ob.disconnect()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  return { ref, inView }
}
