import { Component, type ReactNode } from 'react';

export class ErrorBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  render() {
    if (!this.state.failed) return this.props.children;

    return (
      <main className="vc-card">
        <div className="vc-alert vc-alert--danger" role="alert">
          <h2 className="vc-alert__title">管理台页面加载失败</h2>
          <p className="vc-alert__body">页面显示时发生错误，请重试。</p>
          <button
            type="button"
            className="vc-btn vc-btn--secondary"
            onClick={() => this.setState({ failed: false })}
          >
            重试
          </button>
        </div>
      </main>
    );
  }
}
