import type { ModeMeta, CoatingMode } from '@/types'

/** 三种检测模式（暂定名称，可后续替换为正式工艺名） */
export const MODES: Record<CoatingMode, ModeMeta> = {
  black: {
    key: 'black',
    index: '01',
    title: '黑色数控刀片检测',
    subtitle: 'Black Insert Inspection',
    desc: '针对黑色数控刀片（深色 / TiN 类涂层）表面缺陷的异常定位与类型判定。',
    color: '#1a56db',
    colorSoft: 'rgba(26, 86, 219, 0.10)',
  },
  yellow: {
    key: 'yellow',
    index: '02',
    title: '黄色数控刀片检测',
    subtitle: 'Yellow Insert Inspection',
    desc: '针对黄色数控刀片（发黄 / 变色类涂层）的异常定位与类型判定。',
    color: '#d97706',
    colorSoft: 'rgba(217, 119, 6, 0.10)',
  },
  general: {
    key: 'general',
    index: '03',
    title: '通用物体检测',
    subtitle: 'General Object Inspection (MVTec AD)',
    desc: '基于 MVTec AD 八类混合 MoE 权重，支持瓶子、电缆、胶囊、榛子、金属螺母、螺丝、地毯、木料的异常检测与定位。',
    color: '#0f766e',
    colorSoft: 'rgba(15, 118, 110, 0.10)',
  },
}

export const MODE_LIST: ModeMeta[] = [MODES.black, MODES.yellow, MODES.general]

export function modeName(mode: CoatingMode): string {
  return MODES[mode]?.title ?? mode
}
