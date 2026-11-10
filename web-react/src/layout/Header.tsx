import { useState } from 'react'
import { useNavigate, useLocation } from 'react-router-dom'
import { Input, Breadcrumb, Avatar, Dropdown, type MenuProps } from 'antd'
import {
  MenuOutlined,
  SearchOutlined,
  UserOutlined,
  SettingOutlined,
} from '@ant-design/icons'
import { useAppStore } from '@/stores/app'
import { useUserStore } from '@/stores/user'
import NotificationBell from '@/components/notice/NotificationBell'
import styles from './Header.module.scss'

const pathMap: Record<string, string> = {
  '/detect': '缺陷检测',
  '/records': '记录查询',
  '/workbench': '检测工作台',
  '/settings': '系统设置',
}

export default function HeaderBar() {
  const [keyword, setKeyword] = useState('')
  const navigate = useNavigate()
  const location = useLocation()
  const { toggleMobileMenu } = useAppStore()
  const { userName } = useUserStore()

  const currentPath = location.pathname
  const breadcrumbItems = [
    { title: '首页', path: '/' },
    ...(pathMap[currentPath] ? [{ title: pathMap[currentPath], path: currentPath }] : []),
  ]

  const handleSearch = () => {
    if (keyword.trim()) {
      navigate(`/records?keyword=${encodeURIComponent(keyword.trim())}`)
      setKeyword('')
    }
  }

  const dropdownItems: MenuProps['items'] = [
    { key: 'settings', icon: <SettingOutlined />, label: '系统设置' },
  ]

  const handleMenuClick: MenuProps['onClick'] = ({ key }) => {
    if (key === 'settings') navigate('/settings')
  }

  return (
    <header className={styles.header}>
      <div className={styles.left}>
        <button className={styles.mobileBtn} onClick={toggleMobileMenu}>
          <MenuOutlined />
        </button>
        <Breadcrumb
          className={styles.breadcrumb}
          items={breadcrumbItems.map((item) => ({
            title: item.path ? (
              <a onClick={() => navigate(item.path)} className={styles.breadcrumbLink}>
                {item.title}
              </a>
            ) : item.title,
          }))}
        />
      </div>

      <div className={styles.right}>
        <Input
          className={styles.search}
          prefix={<SearchOutlined style={{ color: '#94a3b8' }} />}
          placeholder="搜索检测记录..."
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          onPressEnter={handleSearch}
          allowClear
        />
        {/* 通知中心入口：审批待办 / 定时任务结果触达 */}
        <NotificationBell />
        <Dropdown menu={{ items: dropdownItems, onClick: handleMenuClick }} placement="bottomRight">
          <div className={styles.user}>
            <Avatar
              size={32}
              icon={<UserOutlined />}
              className={styles.avatar}
            />
            <span className={styles.userName}>{userName}</span>
          </div>
        </Dropdown>
      </div>
    </header>
  )
}