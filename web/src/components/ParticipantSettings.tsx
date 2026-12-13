import { useEffect, useRef, useState } from 'react';
import type { VitaCoreMcpClient } from '../api/mcpClient';
import type { Participant, Participants } from '../api/types';
import { SCOPES } from '../data/model';
import './participants.css';

const label = (v: Participant) => v.context ? v.name + '（' + v.context + '）' : v.name;
const failure = (e: unknown) => e instanceof Error ? e.message : '无法加载人物设置';

export function ParticipantSettings({client, onSaved}: {client: VitaCoreMcpClient; onSaved: () => void}) {
  const [draft, set] = useState<Participants>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [notice, inform] = useState('');
  useEffect(() => {
    const a = new AbortController();
    client.getParticipants({signal:a.signal}).then(d => { if (!a.signal.aborted) set(d); })
      .catch(e => { if (!a.signal.aborted) setError(failure(e)); });
    return () => a.abort();
  }, [client]);
  const section=useRef<HTMLElement>(null);
  useEffect(()=>{
    if(draft?.revision!==undefined && new URLSearchParams(window.location.search).get('settings')==='participants')
      section.current?.scrollIntoView({block:'nearest'});
  },[draft?.revision]);
  if (!draft) return <section className="drawer-sec">{error || '正在读取人物称呼…'}</section>;
  function update(d: Participants) { set(d); inform(''); setError(''); }
  const edit = (i:number, delta:Partial<Participant>) => update({...draft, people:draft.people.map((v,j) => j === i ? {...v,...delta} : v)});
  const save = async () => {
    setBusy(true); setError(''); inform('');
    try {
      set(await client.saveParticipants(draft));
      inform('称呼已更新。原始发言和证据引文保持不变。');
      onSaved();
    } catch(e) { setError(failure(e)); } finally { setBusy(false); }
  };
  return <section ref={section} className="drawer-sec extraction people-settings">
    <div className="sec-mini-h">记忆中的称呼</div>
    <fieldset disabled={busy}>
      <div className="people-pair">
        <label>本人<input maxLength={32} value={draft.owner} onChange={e=>update({...draft,owner:e.target.value})}/></label>
        <label>助手<input maxLength={32} value={draft.agent} onChange={e=>update({...draft,agent:e.target.value})}/></label>
      </div>
      <small>预览　{draft.owner || '本人'}和{draft.agent || '助手'}一起整理了收藏夹。</small>
      <details>
        <summary>其他人物 · {draft.people.length}</summary>
        <p className="small">同名人物可用“大学同学”“项目同事”等说明区分。保存后，在记忆流水编辑摘要时选中文字并插入人物。只在对应范围内显示，不按姓名自动合并。已保存的编号和范围固定。</p>
        {draft.people.map((v,i)=><div className="people-card" key={v.id || i}>
          <div className="people-pair">
            <label>称呼<input value={v.name} maxLength={32} onChange={e=>edit(i,{name:e.target.value})}/></label>
            <label>区分说明<input value={v.context} maxLength={32} onChange={e=>edit(i,{context:e.target.value})}/></label>
          </div>
          <div className="people-row">
            <select aria-label="人物适用范围" value={v.scope} disabled={!!v.id} onChange={e=>edit(i,{scope:e.target.value})}>
              {SCOPES.map(s=><option key={s.id} value={s.id}>{s.label}</option>)}
            </select>
            {v.id ? <small>编号 {v.id.slice(0,8)}</small> : <button className="btn-ghost" onClick={()=>update({...draft,people:draft.people.filter((_,j)=>j!==i)})}>取消添加</button>}
          </div>
        </div>)}
        <button className="btn-ghost" onClick={()=>update({...draft,people:[...draft.people,{id:'',name:'',context:'',scope:'personal_life'}]})}>＋ 添加人物</button>
      </details>
      <button className="btn-ink" disabled={!draft.owner.trim() || !draft.agent.trim() || draft.people.some(v=>!v.name.trim())} onClick={save}>{busy?'保存中…':'保存称呼'}</button>
      {error && <div role="alert" className="err-box">{error}</div>}
      {notice && <small role="status">{notice}</small>}
    </fieldset>
  </section>;
}

export function ParticipantEditor({client,scope,text,change,local}:{client:VitaCoreMcpClient; scope:string; text:string; change:(s:string)=>void; local:boolean}) {
  const [data,set] = useState<Participants>();
  const box=useRef<HTMLTextAreaElement>(null);
  useEffect(()=>{
    if(!local)return;
    const a=new AbortController();
    client.getParticipants({signal:a.signal}).then(d=>{if(!a.signal.aborted)set(d);}).catch(()=>set(undefined));
    return ()=>a.abort();
  },[client,local]);
  const options = new Map<string,string>();
  if(data) {
    options.set('{{owner}}',data.owner);
    options.set('{{agent}}',data.agent);
    for(const v of data.people) if(v.scope===scope) options.set('{{person·'+v.id+'}}',label(v));
  }
  return <>
    <textarea ref={box} rows={4} value={text} onChange={e=>change(e.target.value)} />
    {data && <div className="people-row">
      <select value="" aria-label="插入人物引用" onChange={e=>{
        const area=box.current, token=e.target.value;
        if(!area||!token)return;
        const pos=area.selectionStart;
        change(text.slice(0,pos)+token+text.slice(area.selectionEnd));
        requestAnimationFrame(()=>{area.focus();area.setSelectionRange(pos+token.length,pos+token.length);});
      }}>
        <option value="">插入人物或替换选中内容</option>
        {Array.from(options,([key,name])=><option key={key} value={key}>{name}</option>)}
      </select>
      <small>预览　{text.replace(/\{\{(?:owner|agent|person·[a-f0-9-]+)\}\}/g,t=>options.get(t) ?? '未确认人物')}</small>
    </div>}
  </>;
}

export function EventPerson({client,node,saved}:{client:VitaCoreMcpClient;node:{id:string;scope:string;summary:string};saved:()=>void}) {
  const area=useRef<HTMLTextAreaElement>(null);
  const [data,set]=useState<Participants>();
  const [error,fail]=useState('');
  const [busy,wait]=useState(false);
  const [edit,select]=useState<{start:number;end:number;person:string;name:string}>();
  useEffect(()=>{
    const a=new AbortController();
    client.getParticipants({signal:a.signal}).then(d=>{if(!a.signal.aborted)set(d);}).catch(e=>{if(!a.signal.aborted)fail(failure(e));});
    return ()=>a.abort();
  },[client]);
  return <details className="people-card">
    <summary>指定这条经历中的人物</summary>
    <p className="small">选中一处称呼，再指定人物。仅修改本条经历的选中位置。</p>
    <textarea style={{width:'100%'}} aria-label="选择经历中的人物称呼" rows={5} readOnly ref={area} value={node.summary} />
    {data && <div className="people-row"><select value="" disabled={busy} aria-label="指定人物" onChange={e=>{
      const el=area.current;
      if(!el||!e.target.value)return;
      fail('');select(undefined);
      if(el.selectionStart===el.selectionEnd){fail('请先在上方选中称呼');return;}
      const count=(end:number)=>Array.from(node.summary.slice(0,end)).length;
      select({start:count(el.selectionStart),end:count(el.selectionEnd),person:e.target.value,name:e.target.selectedOptions[0].text});
    }}>
      <option value="">选择人物</option>
      <option value="owner">{data.owner}</option><option value="agent">{data.agent}</option>
      {data.people.filter(v=>v.scope===node.scope).map(v=><option key={v.id} value={v.id}>{label(v)}</option>)}
    </select>
    {edit && <button className="btn-ink" disabled={busy} onClick={async()=>{
      wait(true);
      try{await client.bindEventPerson({event_id:node.id,expected:node.summary,start:edit.start,end:edit.end,person:edit.person});saved();}
      catch(e){fail(failure(e));}finally{wait(false);}
    }}>绑定「{Array.from(node.summary).slice(edit.start,edit.end).join('')}」为 {edit.name}</button>}</div>}
    {error && <div role="alert">{error}</div>}
  </details>;
}
