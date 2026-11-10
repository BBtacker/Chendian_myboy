import { get, post } from './index'

/** MySQL 数据库连接配置 */
export interface MySQLConfig {
  host: string
  port: string
  user: string
  password: string
  dbname: string
}

/**
 * 读取已保存的 MySQL 配置（未保存过则返回 null）
 */
export function getMySQLConfig(): Promise<MySQLConfig | null> {
  return get<MySQLConfig | null>('/settings/mysql')
}

/**
 * 保存并应用 MySQL 配置：
 * 后端会先测试连接，若数据库不存在则自动创建并迁移建表，成功后落盘。
 */
export function saveMySQLConfig(cfg: Omit<MySQLConfig, 'host'> & { host: string }): Promise<string> {
  return post<string>('/settings/mysql', cfg)
}