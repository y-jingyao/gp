import { useState } from 'react'
import { Drawer, Button, Progress, Space, Segmented, message } from 'antd'
import { PauseOutlined, CaretRightOutlined, ReloadOutlined, PlayCircleOutlined } from '@ant-design/icons'
import axios from 'axios'
import { useReplay } from '../store'

const admin = axios.create({
  baseURL: '',
  timeout: 15000,
  headers: { 'X-Admin-Token': 'dev-admin-token' },
})

export default function ReplayConsole() {
  const [open, setOpen] = useState(false)
  const progress = useReplay((s) => s.progress)

  const call = async (url: string, body?: object) => {
    try {
      const { data } = await admin.post(url, body, {
        headers: { 'Content-Type': 'application/json' },
      })
      if (data.code !== 0) message.error(data.message || '操作失败')
      return data
    } catch (e: any) {
      message.error(e?.message || '请求失败')
    }
  }

  const state = progress?.state || 'IDLE'
  const running = state === 'RUNNING'

  return (
    <>
      <Button icon={<PlayCircleOutlined />} onClick={() => setOpen(true)}>
        回放
      </Button>
      <Drawer
        title="回放控制台"
        placement="right"
        width={360}
        open={open}
        onClose={() => setOpen(false)}
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <div>
            <div style={{ fontSize: 12, color: '#888', marginBottom: 4 }}>仿真状态：{state}</div>
            <div style={{ fontSize: 16, fontWeight: 600, marginBottom: 8 }}>
              {progress?.current_time ? progress.current_time : '--'}
            </div>
            <Progress
              percent={Math.round(progress?.progress_pct || 0)}
              status={running ? 'active' : 'normal'}
            />
          </div>
          <Space>
            <Segmented
              value={String(progress?.speed || 1)}
              options={['1', '4', '16', '64', '128'].map((s) => ({ label: `${s}x`, value: s }))}
              onChange={(v) => call('/admin/replay/speed', { speed: Number(v) })}
            />
          </Space>
          <Space>
            <Button
              type="primary"
              icon={running ? <PauseOutlined /> : <CaretRightOutlined />}
              onClick={() => call(running ? '/admin/replay/pause' : '/admin/replay/resume')}
            >
              {running ? '暂停' : '继续'}
            </Button>
            <Button
              icon={<PlayCircleOutlined />}
              onClick={() => {
                call('/admin/replay/start', { speed: progress?.speed || 1 })
              }}
            >
              开始/重启
            </Button>
            <Button danger icon={<ReloadOutlined />} onClick={() => call('/admin/replay/reset')}>
              重置
            </Button>
          </Space>
          <div style={{ fontSize: 12, color: '#666' }}>
            双击面板空白区域也可开关回放抽屉（演示隐藏入口）。
          </div>
        </div>
      </Drawer>
    </>
  )
}