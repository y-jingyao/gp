import { useRef, useState } from 'react'
import { Drawer, Button, Progress, Space, Segmented, Slider, Input, message } from 'antd'
import {
  PauseOutlined,
  CaretRightOutlined,
  ReloadOutlined,
  PlayCircleOutlined,
  StepBackwardOutlined,
  StepForwardOutlined,
} from '@ant-design/icons'
import axios from 'axios'
import { useReplay } from '../store'

const admin = axios.create({
  baseURL: '',
  timeout: 15000,
  headers: { 'X-Admin-Token': 'dev-admin-token' },
})

// 仿真时间轴：5000 个档位对应进度条
const TOTAL = 30000

export default function ReplayConsole() {
  const [open, setOpen] = useState(false)
  const [seekInput, setSeekInput] = useState('')
  const progress = useReplay((s) => s.progress)
  const dragging = useRef(false)

  const state = progress?.state || 'IDLE'
  const running = state === 'RUNNING'
  const pct = progress?.progress_pct || 0
  const speed = progress?.speed || 1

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

  const onSeekPct = async (v: number | number[]) => {
    const p = Array.isArray(v) ? v[0] : v
    if (dragging.current) return
    // 反推仿真时间：progress_pct = idx/total*100
    const minute = Math.round((p / 100) * TOTAL)
    const base = new Date('2026-05-28T09:31:00+08:00')
    const t = new Date(base.getTime() + minute * 60_000)
    const timeStr = `${t.getFullYear()}-${String(t.getMonth() + 1).padStart(2, '0')}-${String(
      t.getDate(),
    ).padStart(2, '0')} ${String(t.getHours()).padStart(2, '0')}:${String(t.getMinutes()).padStart(2, '0')}:00`
    await call('/admin/replay/seek', { time: timeStr })
  }

  const step = async (n: number) => {
    const minute = Math.round((pct / 100) * TOTAL) + n
    if (minute < 0 || minute > TOTAL) return
    const base = new Date('2026-05-28T09:31:00+08:00')
    const t = new Date(base.getTime() + minute * 60_000)
    const timeStr = `${t.getFullYear()}-${String(t.getMonth() + 1).padStart(2, '0')}-${String(
      t.getDate(),
    ).padStart(2, '0')} ${String(t.getHours()).padStart(2, '0')}:${String(t.getMinutes()).padStart(2, '0')}:00`
    await call('/admin/replay/seek', { time: timeStr })
  }

  return (
    <>
      <Button icon={<PlayCircleOutlined />} onClick={() => setOpen(true)}>
        回放
      </Button>
      <Drawer title="回放控制台" placement="right" width={400} open={open} onClose={() => setOpen(false)}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <div style={{ display: 'flex', alignItems: 'baseline', gap: 12 }}>
            <span style={{ fontSize: 18, fontWeight: 700 }}>
              {progress?.current_time?.slice(0, 16).replace('T', ' ') || '--'}
            </span>
            <TagState state={state} />
          </div>
          <Progress
            percent={Math.round(pct)}
            status={running ? 'active' : 'normal'}
            strokeColor={running ? { from: '#0aa', to: '#00e' } : undefined}
          />
          <div style={{ fontSize: 12, color: '#888' }}>
            已回放 {Math.round(pct / 100 * TOTAL)} / {TOTAL} 分钟（{pct.toFixed(2)}%）
          </div>

          <div>
            <div style={{ fontSize: 12, color: '#888', marginBottom: 4 }}>进度条（可拖动跳转）</div>
            <Slider
              min={0}
              max={100}
              step={0.01}
              value={pct}
              onChange={() => { dragging.current = true; }}
              onChangeComplete={(v) => {
                dragging.current = false
                onSeekPct(v)
              }}
              tooltip={{ formatter: (v) => `${Number(v).toFixed(1)}%` }}
            />
          </div>

          <Space>
            <StepBackwardOutlined
              onClick={() => step(-100)}
              style={{ cursor: 'pointer', fontSize: 16 }}
              title="后退100分钟"
            />
            <Button
              type="primary"
              icon={running ? <PauseOutlined /> : <CaretRightOutlined />}
              onClick={() => call(running ? '/admin/replay/pause' : '/admin/replay/resume')}
            >
              {running ? '暂停' : '继续'}
            </Button>
            <Button icon={<PlayCircleOutlined />} onClick={() => call('/admin/replay/start', { speed })}>
              重启
            </Button>
            <Button danger icon={<ReloadOutlined />} onClick={() => call('/admin/replay/reset')}>
              重置
            </Button>
            <StepForwardOutlined
              onClick={() => step(100)}
              style={{ cursor: 'pointer', fontSize: 16 }}
              title="前进100分钟"
            />
          </Space>

          <div>
            <div style={{ fontSize: 12, color: '#888', marginBottom: 4 }}>倍速</div>
            <Segmented
              block
              value={String(speed)}
              options={['1', '4', '16', '64', '128'].map((s) => ({ label: `${s}x`, value: s }))}
              onChange={(v) => call('/admin/replay/speed', { speed: Number(v) })}
            />
            <div style={{ fontSize: 11, color: '#666', marginTop: 4 }}>1x 为现实 1 分钟回放历史 1 分钟</div>
          </div>

          <div>
            <div style={{ fontSize: 12, color: '#888', marginBottom: 4 }}>精确跳转（YYYY-MM-DD HH:mm）</div>
            <Space.Compact style={{ width: '100%' }}>
              <Input
                placeholder="如 2026-06-15 11:00"
                value={seekInput}
                onChange={(e) => setSeekInput(e.target.value)}
                onPressEnter={() => {
                  if (seekInput.length === 16) call('/admin/replay/seek', { time: `${seekInput}:00` })
                  else message.warning('格式：YYYY-MM-DD HH:MM')
                }}
              />
              <Button
                type="primary"
                onClick={() => {
                  if (seekInput.length === 16) call('/admin/replay/seek', { time: `${seekInput}:00` })
                  else message.warning('格式：YYYY-MM-DD HH:MM')
                }}
              >
                跳转
              </Button>
            </Space.Compact>
          </div>
        </div>
      </Drawer>
    </>
  )
}

function TagState({ state }: { state: string }) {
  const colorMap: Record<string, string> = {
    RUNNING: 'green',
    PAUSED: 'orange',
    IDLE: 'default',
    FINISHED: 'blue',
  }
  return (
    <span
      style={{
        fontSize: 12,
        padding: '2px 8px',
        borderRadius: 4,
        background: colorMap[state] === 'green' ? 'rgba(8,153,129,.2)' : 'rgba(255,165,0,.15)',
        color: colorMap[state] === 'green' ? '#089981' : '#d29922',
      }}
    >
      {state === 'RUNNING' ? '运行中' : state === 'PAUSED' ? '已暂停' : state === 'FINISHED' ? '已完成' : '未开始'}
    </span>
  )
}