import { useState, useEffect } from 'react';
import type { VitaCtx } from '../App';

export function OAuthOwner({ctx}: {ctx: VitaCtx}) {
  const {source} = ctx;
  const [account, setAccount] = useState<{username: string; issuer: string}>();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  useEffect(() => {
    let alive = true;
    setAccount(undefined);
    setMessage('');
    source.oauthOwner?.().then(data => { if (alive) setAccount(data); })
      .catch(e => { if (alive) setMessage(e.message); });
    return () => { alive = false; };
  }, [source]);

  async function save(form: HTMLFormElement, disable = false) {
    if (busy || !source.oauthOwner) return;
    const data = new FormData(form);
    const password = String(data.get('password'));
    if (disable && !window.confirm('关闭账号密码登录？以后授权需要一次性验证码，已连接的应用仍可使用。')) return;
    if (!disable && password !== data.get('repeat')) {
      setMessage('两次密码不一致，请重新输入。');
      return;
    }
    setBusy(true);
    setMessage('');
    try {
      const next = await source.oauthOwner(disable ? null : {username: String(data.get('username')), password});
      form.reset();
      setAccount(next);
      setMessage(disable ? '已关闭账号密码登录。' : '已保存，下次授权可以使用这个账号。');
    } catch (e) {
      setMessage(e instanceof Error ? e.message : '保存失败，请检查管理员凭据。');
    } finally {
      setBusy(false);
    }
  }
  return <section className="oauth-owner">
    <h2>远程应用登录</h2>
    {!source.oauthOwner ? <p>请连接本机网关后再设置账号。</p> : !account ?
      <p role="status">{message || '正在读取登录设置…'}</p> :
      <>
        <p>在 <strong>{account.issuer}</strong> 核对应用并授权。只在这个站点输入密码，保留一次性验证码作为备用。</p>
        <form key={account.username} method="post" onSubmit={e => {e.preventDefault(); void save(e.currentTarget);}}>
          <label>VitaCore 账号<input name="username" autoComplete="username" required maxLength={64} defaultValue={account.username}/></label>
          <label>新密码<input name="password" type="password" autoComplete="new-password" required minLength={15} maxLength={128} placeholder="至少 15 个字符，请使用独立密码"/></label>
          <label>确认密码<input name="repeat" type="password" autoComplete="new-password" required maxLength={128}/></label>
          <div>
            <button className="btn-ink" disabled={busy}>{account.username ? '更新登录信息' : '启用账号登录'}</button>
            {account.username && <button type="button" className="btn-ghost" disabled={busy}
              onClick={e => void save(e.currentTarget.form!, true)}>关闭账号登录</button>}
          </div>
        </form>
        <p role="status">{message}</p>
        <p>修改或关闭登录不影响已授权的应用。访问令牌有效期为 2 小时，新授权默认保持连接，每次刷新后续期 90 天。</p>
      </>}
  </section>;
}
