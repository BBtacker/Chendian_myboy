import { Card, Skeleton, Space } from 'antd'

/** 工作台页面骨架屏 */
export function WorkbenchSkeleton() {
  return (
    <div style={{ display: 'flex', gap: 24, flexWrap: 'wrap' }}>
      <div style={{ flex: '1 1 460px', minWidth: 400 }}>
        <Card>
          <Skeleton active paragraph={{ rows: 1 }} title={{ width: '30%' }} />
          <div className="skeleton" style={{ height: 200, marginTop: 16, borderRadius: 10 }} />
        </Card>
        <div style={{ marginTop: 20 }}>
          <Card>
            <Skeleton active paragraph={{ rows: 1 }} title={{ width: '30%' }} />
            <div className="skeleton" style={{ height: 280, marginTop: 16, borderRadius: 10 }} />
          </Card>
        </div>
      </div>
      <div style={{ flex: '1 1 400px', minWidth: 360 }}>
        <Card>
          <Skeleton active paragraph={{ rows: 6 }} title={{ width: '40%' }} />
        </Card>
      </div>
    </div>
  )
}

/** 记录列表骨架屏 */
export function RecordsSkeleton() {
  return (
    <div>
      <Card style={{ marginBottom: 20 }}>
        <div style={{ display: 'flex', gap: 16, flexWrap: 'wrap' }}>
          <div className="skeleton" style={{ width: 220, height: 220, borderRadius: 14, flexShrink: 0 }} />
          <div className="skeleton" style={{ width: 220, height: 220, borderRadius: 14, flexShrink: 0 }} />
        </div>
      </Card>
      <Card>
        <Space style={{ marginBottom: 16 }} size={12}>
          <Skeleton.Button active size="small" />
          <Skeleton.Button active size="small" />
          <Skeleton.Button active size="small" />
          <Skeleton.Button active size="small" />
        </Space>
        <Skeleton active title={false} paragraph={{ rows: 8 }} />
      </Card>
    </div>
  )
}

/** 通用卡片骨架屏 */
export function CardSkeleton({ rows = 3 }: { rows?: number }) {
  return (
    <Card>
      <Skeleton active paragraph={{ rows }} />
    </Card>
  )
}