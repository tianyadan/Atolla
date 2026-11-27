import LoginJellyShowcase from './LoginJellyShowcase.jsx'
import StrokeText from './StrokeText.jsx'
import { CURRENT_VERSION } from './changelog.js'

/** Atolla 未登录默认首页：品牌动效与管理员认证合为单一入口。 */
export default function AtollaLogin({
  needsRegister,
  username,
  password,
  confirmPassword,
  busy,
  error,
  setupLoading,
  onUsernameChange,
  onPasswordChange,
  onConfirmPasswordChange,
  onSubmit,
}) {
  return (
    <main className="atolla-auth-shell">
      <section className="atolla-auth-brand" aria-label="Atolla">
        <div className="atolla-auth-stars" aria-hidden="true">
          <i /><i /><i /><i /><i /><i /><i />
          <i /><i /><i /><i /><i /><i /><i />
        </div>
        <div className="atolla-auth-jelly" aria-hidden="true">
          <LoginJellyShowcase size={168} />
        </div>
        <div className="atolla-auth-copy">
          <span className="atolla-auth-eyebrow">LOCAL AGENT WORKSPACE</span>
          <h1 className="atolla-auth-title">
            <StrokeText
              text="Atolla"
              strokeColor="#ffffff"
              fillColor="#ffffff"
              className="atolla-auth-stroke-text"
            />
          </h1>
          <p>让数字员工在你的设备上协作、执行与沉淀。</p>
        </div>
      </section>

      <section className="atolla-auth-panel">
        <div className="atolla-auth-form-wrap">
          <div className="atolla-auth-wordmark">
            <img src="/brand-jellyfish-white.png" alt="Atolla" />
          </div>
          <div className="atolla-auth-heading">
            <p>{needsRegister ? 'INITIAL SETUP' : 'WELCOME BACK'}</p>
            <h2>{needsRegister ? '创建本机管理员' : '登录工作台'}</h2>
            <span>{needsRegister ? '这是本机首次启动，请设置管理员账号。' : '使用本机管理员账号继续。'}</span>
          </div>

          <form className="atolla-auth-form" onSubmit={onSubmit}>
            <label>
              <span>账号</span>
              <input
                value={username}
                onChange={(event) => onUsernameChange(event.target.value)}
                autoComplete="username"
                disabled={busy || setupLoading}
                placeholder="输入管理员账号"
                autoFocus
              />
            </label>
            <label>
              <span>密码</span>
              <input
                type="password"
                value={password}
                onChange={(event) => onPasswordChange(event.target.value)}
                autoComplete={needsRegister ? 'new-password' : 'current-password'}
                disabled={busy || setupLoading}
                placeholder="输入密码"
              />
            </label>
            <div className={`atolla-auth-confirm${needsRegister ? ' is-visible' : ''}`} aria-hidden={!needsRegister}>
              <label>
                <span>确认密码</span>
                <input
                  type="password"
                  value={confirmPassword}
                  onChange={(event) => onConfirmPasswordChange(event.target.value)}
                  autoComplete="new-password"
                  disabled={busy || setupLoading || !needsRegister}
                  tabIndex={needsRegister ? 0 : -1}
                  placeholder="再次输入密码"
                />
              </label>
            </div>
            {error ? <p className="atolla-auth-error" role="alert">{error}</p> : null}
            <button type="submit" disabled={busy || setupLoading || !username.trim() || !password}>
              <span>{setupLoading ? '正在检查…' : busy ? '正在进入…' : needsRegister ? '创建账号并进入' : '进入 Atolla'}</span>
              <span aria-hidden="true">→</span>
            </button>
          </form>

          <div className="atolla-auth-foot">
            <span><i />本地运行</span>
            <span>v{CURRENT_VERSION}</span>
          </div>
        </div>
      </section>
    </main>
  )
}
