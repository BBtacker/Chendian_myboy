import { useEffect, useRef } from 'react'

/**
 * 视差滚动：为容器内所有带 [data-speed] 的元素按滚动位置做垂直位移。
 * speed 为正向下偏移、负向上偏移，绝对值越大移动越明显。
 */
export function useParallax<T extends HTMLElement = HTMLDivElement>() {
  const ref = useRef<T>(null)

  useEffect(() => {
    const container = ref.current
    if (!container) return
    const layers = Array.from(
      container.querySelectorAll<HTMLElement>('[data-speed]'),
    )
    if (layers.length === 0) return

    let raf = 0
    const update = () => {
      const rect = container.getBoundingClientRect()
      // 容器中心相对视口中心的偏移量（-1 ~ 1 量级）
      const progress =
        (rect.top + rect.height / 2 - window.innerHeight / 2) / window.innerHeight
      layers.forEach((layer) => {
        const speed = parseFloat(layer.dataset.speed || '0')
        layer.style.transform = `translate3d(0, ${(-progress * speed * 100).toFixed(1)}px, 0)`
      })
    }
    const onScroll = () => {
      cancelAnimationFrame(raf)
      raf = requestAnimationFrame(update)
    }
    update()
    window.addEventListener('scroll', onScroll, { passive: true })
    window.addEventListener('resize', onScroll)
    return () => {
      cancelAnimationFrame(raf)
      window.removeEventListener('scroll', onScroll)
      window.removeEventListener('resize', onScroll)
    }
  }, [])

  return ref
}
