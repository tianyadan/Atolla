/** 登录完成后的品牌过渡页：只承接首轮数据加载，不介入工作台业务状态。 */
export default function AtollaLaunchScreen({ message = '正在准备你的工作台' }) {
  return (
    <section className="atolla-launch" role="status" aria-live="polite" aria-label={message}>
      <div className="atolla-launch-stars" aria-hidden="true">
        <i /><i /><i /><i /><i /><i /><i />
        <i /><i /><i /><i /><i /><i /><i />
      </div>
      <div className="atolla-launch-content">
        <div className="atolla-launch-brand" aria-hidden="true">
          <img src="/brand-jellyfish-white.png" alt="" />
          <span>ATOLLA</span>
        </div>
        <div className="atolla-launch-rule" aria-hidden="true"><i /></div>
        <h1>{message}</h1>
        <p>正在同步数字员工与最近对话</p>
        <div className="atolla-launch-progress" aria-hidden="true">
          <span /><span /><span />
        </div>
      </div>
      <small>LOCAL AGENT WORKSPACE</small>
    </section>
  )
}
