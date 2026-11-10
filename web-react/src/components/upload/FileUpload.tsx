import { useState, useRef, useCallback } from 'react'
import { Radio, Button, Progress, Tag, App } from 'antd'
import {
  InboxOutlined, PictureOutlined, DeleteOutlined, PlusOutlined, FolderOpenOutlined, CloudUploadOutlined,
} from '@ant-design/icons'
import type { UploadFileItem, UploadSource } from '@/types'
import styles from './FileUpload.module.scss'

interface Props {
  files: UploadFileItem[]
  uploading: boolean
  onFilesChange: (files: UploadFileItem[], rawFiles: File[]) => void
  onUpload: () => void
  onClear: () => void
}

export default function FileUpload({ files: fileList, uploading, onFilesChange, onUpload, onClear }: Props) {
  const { message } = App.useApp()
  const [source, setSource] = useState<UploadSource>('local')
  const [isDragover, setDragover] = useState(false)
  const [isFolder, setIsFolder] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)
  const rawFilesRef = useRef<File[]>([])

  const addFiles = useCallback((newFiles: FileList | File[]) => {
    const valid = Array.from(newFiles).filter((f) => {
      if (!f.type.startsWith('image/') && !/\.(jpg|jpeg|png|bmp|tiff|tif)$/i.test(f.name)) {
        message.warning(`${f.name} 不是支持的图片格式`)
        return false
      }
      if (f.size > 50 * 1024 * 1024) {
        message.warning(`${f.name} 超过 50MB 限制`)
        return false
      }
      return true
    })

    if (valid.length === 0) return

    const items: UploadFileItem[] = valid.map((f) => ({
      uid: `${Date.now()}_${Math.random().toString(36).slice(2)}`,
      name: f.name,
      status: 'ready' as const,
      progress: 0,
    }))

    rawFilesRef.current = [...rawFilesRef.current, ...valid]
    onFilesChange([...fileList, ...items], rawFilesRef.current)
  }, [fileList, onFilesChange])

  const handleDrop = (e: React.DragEvent) => {
    e.preventDefault()
    setDragover(false)
    if (e.dataTransfer.files) addFiles(e.dataTransfer.files)
  }

  const handleRemove = (uid: string) => {
    const idx = fileList.findIndex((f) => f.uid === uid)
    const newFiles = fileList.filter((f) => f.uid !== uid)
    rawFilesRef.current.splice(idx, 1)
    onFilesChange(newFiles, rawFilesRef.current)
  }

  const handleClear = () => {
    rawFilesRef.current = []
    onClear()
  }

  return (
    <div className={styles.container}>
      {/* 上传方式切换 */}
      <div className={styles.sourceSwitch}>
        <Radio.Group
          value={source}
          onChange={(e) => setSource(e.target.value)}
          size="small"
          optionType="button"
          buttonStyle="solid"
        >
          <Radio.Button value="local">
            <CloudUploadOutlined /> 本地上传
          </Radio.Button>
          <Radio.Button value="oss">
            <CloudUploadOutlined /> 阿里云 OSS
          </Radio.Button>
        </Radio.Group>
      </div>

      {/* 拖拽区域 */}
      <div
        className={`${styles.uploadArea} ${isDragover ? styles.dragover : ''} ${fileList.length > 0 ? styles.hasFiles : ''}`}
        onDragOver={(e) => { e.preventDefault(); setDragover(true) }}
        onDragLeave={() => setDragover(false)}
        onDrop={handleDrop}
        onClick={() => inputRef.current?.click()}
      >
        {/* key 用于强制重挂载：切换文件夹/单文件时确保 webkitdirectory 属性真正生效或移除 */}
        <input
          key={isFolder ? 'folder-input' : 'file-input'}
          ref={inputRef}
          type="file"
          multiple
          accept={isFolder ? undefined : 'image/*'}
          {...(isFolder ? { webkitdirectory: '', directory: '' } as any : {})}
          style={{ display: 'none' }}
          onChange={(e) => { if (e.target.files) addFiles(e.target.files); e.target.value = '' }}
        />

        {fileList.length === 0 ? (
          <div className={styles.placeholder}>
            <div className={styles.uploadIconWrapper}>
              <InboxOutlined className={styles.uploadIcon} />
              {/* 脉冲环 */}
              <div className={styles.pulseRing} />
            </div>
            <p className={styles.title}>拖拽图片到此处，或点击上传</p>
            <p className={styles.hint}>
              支持 JPG、PNG、BMP、TIFF，单张不超过 50MB
            </p>
            <Button
              type="link"
              size="small"
              className={styles.folderBtn}
              onClick={(e) => { e.stopPropagation(); setIsFolder(!isFolder) }}
            >
              {isFolder ? '切换为单文件' : (
                <><FolderOpenOutlined /> 文件夹上传</>
              )}
            </Button>
          </div>
        ) : (
          <div className={styles.fileList}>
            {fileList.map((file) => (
              <div key={file.uid} className={styles.fileItem}>
                <div className={styles.fileInfo}>
                  <div className={styles.fileIconBox}>
                    <PictureOutlined />
                  </div>
                  <span className={styles.fileName}>{file.name}</span>
                  <div className={styles.fileTags}>
                    {file.status === 'uploading' && <Tag color="processing">{file.progress}%</Tag>}
                    {file.status === 'success' && <Tag color="success">完成</Tag>}
                    {file.status === 'error' && <Tag color="error">失败</Tag>}
                  </div>
                </div>
                {file.status === 'uploading' && (
                  <Progress percent={file.progress} size="small" showInfo={false} strokeColor="#1a56db" trailColor="#f1f5f9" style={{ flex: 1, margin: '0 12px' }} />
                )}
                {file.status !== 'uploading' && (
                  <Button type="text" danger size="small" icon={<DeleteOutlined />} onClick={(e) => { e.stopPropagation(); handleRemove(file.uid) }} />
                )}
              </div>
            ))}
            <div className={styles.addMore} onClick={(e) => { e.stopPropagation(); inputRef.current?.click() }}>
              <PlusOutlined /> 添加更多图片
            </div>
          </div>
        )}
      </div>

      {/* 操作按钮 */}
      {fileList.length > 0 && (
        <div className={styles.actions}>
          <Button onClick={handleClear} disabled={uploading}>清空</Button>
          <Button
            type="primary"
            loading={uploading}
            onClick={onUpload}
            className={styles.detectBtn}
          >
            {uploading ? '检测中...' : '开始检测'}
          </Button>
        </div>
      )}
    </div>
  )
}