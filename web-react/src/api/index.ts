// ============================================================
// BCDD API 请求封装
// ============================================================
import axios, { type AxiosInstance, type AxiosRequestConfig, type InternalAxiosRequestConfig } from 'axios'
import type { ApiResponse } from '@/types'
import { getGlobalMessage } from '@/utils/message'

// 允许请求级静默：后台预取/轮询类请求可传 { silent: true }，失败时不再弹全局错误提示，
// 由调用方自行降级（避免后端临时不可用时每个预取请求都弹一条『网络错误』刷屏）
declare module 'axios' {
  export interface AxiosRequestConfig {
    silent?: boolean
  }
}

// 网络错误提示去重：短时间窗口内只弹一次，防止同一时刻多个请求失败时连续弹窗
let lastErrToastAt = 0
function toastOnce(msg: string, windowMs = 3000): void {
  const now = Date.now()
  if (now - lastErrToastAt < windowMs) return
  lastErrToastAt = now
  getGlobalMessage().error(msg)
}

const isSilent = (config?: InternalAxiosRequestConfig | AxiosRequestConfig): boolean =>
  Boolean((config as InternalAxiosRequestConfig & { silent?: boolean })?.silent)

const http: AxiosInstance = axios.create({
  baseURL: '/api/v1',
  timeout: 30000,
  headers: { 'Content-Type': 'application/json' },
})

http.interceptors.request.use((config: InternalAxiosRequestConfig) => {
  const token = localStorage.getItem('bcdd_token')
  if (token && config.headers) {
    config.headers.Authorization = `Bearer ${token}`
  }
  return config
})

http.interceptors.response.use(
  (response) => {
    const res = response.data as ApiResponse
    // 后端 model.Success/PageSuccess 返回 code=0；兼容 200 与 0 两种成功约定
    if (res.code !== 0 && res.code !== 200) {
      if (!isSilent(response.config)) toastOnce(res.message || '请求失败', 1500)
      return Promise.reject(new Error(res.message))
    }
    return response
  },
  (error) => {
    // 静默请求：不提示，交给调用方处理
    if (!isSilent(error.config)) {
      toastOnce(error.response?.data?.message || '网络错误')
    }
    return Promise.reject(error)
  },
)

export function get<T = unknown>(url: string, params?: Record<string, unknown>, opts?: { silent?: boolean }): Promise<T> {
  return http.get(url, { params, silent: opts?.silent ?? false }).then((res) => res.data.data)
}

export function post<T = unknown>(url: string, data?: unknown, opts?: { silent?: boolean }): Promise<T> {
  return http.post(url, data, { silent: opts?.silent ?? false }).then((res) => res.data.data)
}

export function put<T = unknown>(url: string, data?: unknown, opts?: { silent?: boolean }): Promise<T> {
  return http.put(url, data, { silent: opts?.silent ?? false }).then((res) => res.data.data)
}

export function del<T = unknown>(url: string, opts?: { silent?: boolean }): Promise<T> {
  return http.delete(url, { silent: opts?.silent ?? false }).then((res) => res.data.data)
}

export function uploadFile<T = unknown>(
  url: string,
  formData: FormData,
  onProgress?: (p: number) => void,
): Promise<T> {
  return http
    .post(url, formData, {
      headers: { 'Content-Type': 'multipart/form-data' },
      onUploadProgress: (e) => {
        if (e.total && onProgress) onProgress(Math.round((e.loaded * 100) / e.total))
      },
    })
    .then((res) => res.data.data)
}

export default http