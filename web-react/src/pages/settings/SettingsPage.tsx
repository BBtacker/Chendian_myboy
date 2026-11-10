import { useEffect, useState } from 'react'
import { Card, Form, Input, Button, Switch, Divider, Typography, Alert, Spin, App } from 'antd'
import { SaveOutlined, ApiOutlined, CloudOutlined, DatabaseOutlined, LinkOutlined } from '@ant-design/icons'
import { getMySQLConfig, saveMySQLConfig } from '@/api/settings'
import styles from './SettingsPage.module.scss'

const { Title, Text } = Typography

export default function SettingsPage() {
  const { message } = App.useApp()
  const [form] = Form.useForm()
  const [mysqlForm] = Form.useForm()
  const [loadingConfig, setLoadingConfig] = useState(false)
  const [savingMysql, setSavingMysql] = useState(false)
  const [mysqlState, setMysqlState] = useState<'idle' | 'saving' | 'ok' | 'error'>('idle')
  const [hasSavedConfig, setHasSavedConfig] = useState(false)

  // 加载已保存的 MySQL 配置回填
  useEffect(() => {
    setLoadingConfig(true)
    getMySQLConfig()
      .then((cfg) => {
        if (cfg) {
          setHasSavedConfig(true)
          mysqlForm.setFieldsValue({
            host: cfg.host || '127.0.0.1',
            port: cfg.port || '3306',
            user: cfg.user || 'root',
            password: cfg.password || '',
            dbname: cfg.dbname || 'bcdd',
          })
        }
      })
      .catch(() => { /* 读取失败不阻塞 */ })
      .finally(() => setLoadingConfig(false))
  }, [mysqlForm])

  const handleSave = async () => {
    const values = await form.validateFields()
    // 保存设置到 localStorage（实际应通过 API 保存到后端）
    Object.entries(values).forEach(([key, value]) => {
      localStorage.setItem(`bcdd_${key}`, String(value ?? ''))
    })
    message.success('设置已保存')
  }

  const handleSaveMysql = async () => {
    const values = await mysqlForm.validateFields()
    setSavingMysql(true)
    setMysqlState('saving')
    try {
      await saveMySQLConfig({
        host: values.host || '127.0.0.1',
        port: values.port || '3306',
        user: values.user,
        password: values.password || '',
        dbname: values.dbname,
      })
      setHasSavedConfig(true)
      setMysqlState('ok')
      message.success('MySQL 配置已保存并连接成功（数据库不存在时已自动创建）')
    } catch (e) {
      setMysqlState('error')
      message.error('MySQL 配置保存失败，请检查连接信息')
    } finally {
      setSavingMysql(false)
    }
  }

  return (
    <div className={styles.page}>
      <Title level={4} style={{ marginBottom: 24 }}>系统设置</Title>

      {/* MySQL 数据库配置 */}
      <Card
        className={styles.card}
        title={<><DatabaseOutlined /> MySQL 数据库配置</>}
        extra={
          loadingConfig ? <Spin size="small" /> : (
            <Button icon={<LinkOutlined />} size="small" onClick={handleSaveMysql} loading={savingMysql} type="primary">
              保存并连接
            </Button>
          )
        }
      >
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 16 }}
          message="检测记录等业务数据存储于此。保存时后端会测试连接，若指定数据库不存在则自动创建并建表。"
        />
        <Form form={mysqlForm} layout="vertical" initialValues={{ host: '127.0.0.1', port: '3306', user: 'root', dbname: 'bcdd' }}>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(2, 1fr)', gap: 16 }}>
            <Form.Item name="host" label="主机地址" rules={[{ required: true, message: '请输入主机地址' }]}>
              <Input placeholder="127.0.0.1" />
            </Form.Item>
            <Form.Item name="port" label="端口" rules={[{ required: true, message: '请输入端口' }]}>
              <Input placeholder="3306" />
            </Form.Item>
            <Form.Item name="user" label="用户名" rules={[{ required: true, message: '请输入用户名' }]}>
              <Input placeholder="root" />
            </Form.Item>
            <Form.Item name="password" label="密码">
              <Input.Password placeholder="请输入密码" />
            </Form.Item>
            <Form.Item name="dbname" label="数据库名" rules={[{ required: true, message: '请输入数据库名' }]} style={{ gridColumn: '1 / -1' }}>
              <Input placeholder="bcdd" />
            </Form.Item>
          </div>
        </Form>
        {hasSavedConfig && mysqlState === 'ok' && (
          <Text type="success">已连接并保存配置，后续启动将自动应用。</Text>
        )}
        {mysqlState === 'error' && (
          <Text type="danger">连接失败，请检查地址 / 账号 / 密码 / 权限是否正确。</Text>
        )}
      </Card>

      <Divider style={{ margin: '8px 0 24px' }} />

      <Form
        form={form}
        layout="vertical"
        initialValues={{
          ossEndpoint: localStorage.getItem('bcdd_ossEndpoint') || '',
          ossBucket: localStorage.getItem('bcdd_ossBucket') || '',
          ossAccessKey: localStorage.getItem('bcdd_ossAccessKey') || '',
          inferenceUrl: localStorage.getItem('bcdd_inferenceUrl') || 'http://localhost:5000',
          autoDetect: localStorage.getItem('bcdd_autoDetect') === 'true',
        }}
      >
        {/* OSS 配置 */}
        <Card className={styles.card} title={<><CloudOutlined /> 阿里云 OSS 配置</>}>
          <Form.Item name="ossEndpoint" label="Endpoint">
            <Input placeholder="oss-cn-hangzhou.aliyuncs.com" />
          </Form.Item>
          <Form.Item name="ossBucket" label="Bucket">
            <Input placeholder="your-bucket-name" />
          </Form.Item>
          <Form.Item name="ossAccessKey" label="Access Key">
            <Input.Password placeholder="输入 Access Key" />
          </Form.Item>
        </Card>

        {/* 推理服务配置 */}
        <Card className={styles.card} title={<><ApiOutlined /> 推理服务配置</>}>
          <Form.Item name="inferenceUrl" label="推理服务地址">
            <Input placeholder="http://localhost:5000" />
          </Form.Item>
          <Form.Item name="autoDetect" label="上传后自动检测" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Card>

        <Button type="primary" icon={<SaveOutlined />} size="large" onClick={handleSave}>
          保存其他设置
        </Button>
      </Form>
    </div>
  )
}