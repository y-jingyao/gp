import { Component } from 'react'
import type { ReactNode } from 'react'
import { Alert } from 'antd'

interface Props {
  children: ReactNode
}
interface State {
  hasError: boolean
  message: string
}

/** 错误边界：局部组件（如K线图）崩溃时只降级为告警条，不黑整屏 */
export default class ErrorBoundary extends Component<Props, State> {
  constructor(props: Props) {
    super(props)
    this.state = { hasError: false, message: '' }
  }
  static getDerivedStateFromError(err: Error): State {
    return { hasError: true, message: err.message }
  }
  componentDidCatch(error: Error, info: { componentStack: string }) {
    console.error('[ErrorBoundary]', error, info)
  }
  render() {
    if (this.state.hasError) {
      return <Alert type="error" message="组件渲染失败" description={this.state.message} showIcon />
    }
    return this.props.children
  }
}