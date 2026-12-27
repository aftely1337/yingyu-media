import { useEffect, useState } from "react";
import { DuplicateBackupNotice } from "../DuplicateBackupNotice";
import { v2Duplicates, type AdminQualityMedia, type DuplicateAction, type DuplicatePage } from "../api";

const states: Record<string, string> = {
  budget: "本轮比对达到预算，请继续索引", off: "未启动", running: "正在索引", verifying: "正在限速核对全文", playback: "等待播放结束", stopping: "正在暂停",
  paused: "可继续索引", done: "本轮完成", offline: "媒体目录暂离",
  space: "空间不足，需预留 1 GiB 和写入缓冲", error: "索引中断，请重试",
};

function bitrate(media: AdminQualityMedia) {
  return media.seconds ? Math.round(media.size * 8 / media.seconds / 1000) : 0;
}

function recommendation([a, b]: AdminQualityMedia[]) {
  const pixels = a.width * a.height - b.width * b.height;
  const rate = bitrate(a) - bitrate(b);
  if (!a.width || !b.width || !a.seconds || !b.seconds) return "资料不足，请人工核对";
  if (!pixels && !rate) return "参数相同，建议按归档需要任选一份";
  return "建议保留 " + ((pixels || rate) > 0 ? "A" : "B") + (pixels ? " · 分辨率较高" : " · 平均码率较高");
}

export function DuplicatePanel() {
  const [reviewed, setReviewed] = useState(false);
  const [page, setPage] = useState<DuplicatePage>();
  const [history, setHistory] = useState([""]);
  const [selected, setSelected] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const running = ["running", "verifying", "playback", "stopping"].includes(page?.state ?? "");

  const reviewable = page?.items.filter(item => item.reviewable) ?? [];

  useEffect(() => {
    if (busy) return;
    let current = true;
    let timer: number | undefined;
    async function load(after = history[history.length - 1]) {
      try {
        const result = await v2Duplicates(reviewed ? "reviewed" : "list", after);
        if (!current) return;
        if (result.count === 0 && result.resume) {
          timer = window.setTimeout(() => void load(result.resume), 100);
          return;
        }
        setPage(result);
        setSelected(previous => previous.filter(token => result.items.some(item => item.reviewable && item.token === token)));
        if (["running", "verifying", "playback", "stopping"].includes(result.state)) timer = window.setTimeout(load, 1800);
      } catch {
        if (current) { setError(true); setPage(undefined); }
      }
    }
    void load();
    return () => { current = false; window.clearTimeout(timer); };
  }, [busy, history, refresh, reviewed]);

  async function act(action: DuplicateAction) {
    setBusy(true);
    setError(false);
    try {
      await v2Duplicates(action, "", action === "start" || action === "pause" ? [] : selected);
      if (action === "start" || (reviewed && action === "undo")) setHistory([""]);
      setSelected([]);
    } catch { setError(true); }
    finally { setBusy(false); setRefresh(n => n + 1); }
  }

  function navigate(next: string[]) {
    setSelected([]);
    setPage(undefined);
    setError(false);
    setHistory(next);
  }

  return <section aria-label="全库视频查重">
    <h3>全库视频查重</h3>
    <p>手动启动，跨批对照。复核标记由管理员共享，按条目和全文摘要独立保存，清理索引后重新扫描可恢复。</p>
    <DuplicateBackupNotice />
    <div className="admin-media-toolbar">
      <button className="admin-btn" disabled={busy || !page || page.state === "stopping"} onClick={() => void act(running ? "pause" : "start")}>
        {running ? "暂停索引" : page?.state === "off" ? "启动全库查重" : page?.state === "done" && !page.pending ? "增量检查" : "继续索引"}
      </button>
      <button className="admin-btn" disabled={busy} onClick={() => navigate([""])}>刷新候选</button>
      <button className="admin-btn" disabled={busy} aria-pressed={reviewed} onClick={() => { setReviewed(!reviewed); navigate([""]); }}>
        {reviewed ? "返回候选" : "复核记录"}
      </button>
      <span role="status">{page && states[page.state]}</span>
    </div>
    {error && <p role="alert">操作失败或候选已变更，请刷新后重试。</p>}
    {page && page.state !== "off" && <>
      <p>本轮新建 {page.indexed} · 复用 {page.reused} · 仅字节 {page.bytesOnly} · 暂离或不可读 {page.offline} · 隐藏 {page.hidden} · 已移出目录 {page.deleted}</p>
      <p>本轮比较 {page.compared} 次 · 每轮上限 768 次</p>
      <p>索引已存 {page.pairs.toLocaleString("en-US")} 对，新增上限 8,192 对（含暂离候选）。</p>
      {page.saturated && <p role="status">{page.pairs > 8192 ? "已保留超限的旧候选。" : "候选已满。"}暂停新增候选，释放名额后下次扫描自动补查。</p>}
      {page.blocked > 0 && <p role="status">容量补查队列还有 {page.blocked} 项。</p>}
      {page.legacy > 0 && <p role="status">旧版有 {page.legacy} 项完成状态待核实，有空位时分批复查。</p>}
      {page.pending > 0 && <p role="status">密集组中有 {page.pending} 项待第二轮比对。</p>}
      {page.limited > 0 && <p role="status">
        有 {page.limited} 项已用完两个窗口，未穷尽比对。每轮核对 8 个同摘要和 16 个近时长条目，可能漏报。
      </p>}
      <p>本页 {page.count} 对 · 画面相似仅供复核，未采样的内容可能不同。</p>
      {!!reviewable.length && <div className="admin-media-toolbar">
        <label><input type="checkbox" checked={selected.length === reviewable.length} onChange={e => setSelected(e.target.checked ? reviewable.map(i => i.token) : [])} /> 全选本页</label>
        <button className="admin-btn" disabled={busy || !selected.length} onClick={() => void act("confirm")}>确认重复</button>
        <button className="admin-btn" disabled={busy || !selected.length} onClick={() => void act("ignore")}>忽略所选</button>
        <button className="admin-btn" disabled={busy || !selected.length} onClick={() => void act("undo")}>撤销标记</button>
      </div>}
      {!page.items.length && <p>{reviewed ? "本页暂无有效复核记录。" : "本页暂无可复核候选。"}</p>}
      {page.items.map(item => <article key={item.token} style={{ borderBottom: "1px solid currentColor", paddingBlock: 16 }}>
        <label><input type="checkbox" disabled={!item.reviewable} checked={selected.includes(item.token)} onChange={e => setSelected(e.target.checked ? [...selected, item.token] : selected.filter(t => t !== item.token))} />
          <strong>{item.kind}</strong> · {!item.reviewable ? "待核对全文，请完成索引" : item.review === "confirm" ? "已确认" : item.review === "ignore" ? "已忽略" : "待复核"}
        </label>
        <p>{item.evidence}</p>
        <div style={{ display: "grid", gap: 12, gridTemplateColumns: "repeat(auto-fit,minmax(min(100%,260px),1fr))" }}>
          {item.pair.map((media, i) => <div key={media.itemId} style={{ overflowWrap: "anywhere" }}>
            {media.cover ? <img src={"data:image/jpeg;base64," + media.cover} alt={media.name + " 抽帧封面"} width="128" style={{ display: "block", aspectRatio: media.width + "/" + media.height }} /> : <span>无抽帧封面 · </span>}
            <b>{i ? "B" : "A"} · {media.name}</b><br />
            {media.width ? media.width + " × " + media.height : "分辨率未知"} · {media.seconds ? media.seconds.toFixed(2) + " 秒" : "时长未知"}<br />
            {bitrate(media) ? "约 " + bitrate(media) + " kb/s" : "码率未知"} · {media.size.toLocaleString()} 字节<br />
            <small>{media.workId} · {media.itemId}</small>
          </div>)}
        </div>
        <p>{recommendation(item.pair)}</p>
      </article>)}
      <div className="admin-media-toolbar">
        {history.length > 1 && <button className="admin-btn" disabled={busy} onClick={() => navigate(history.slice(0,-1))}>上一页候选</button>}
        {page.resume && <button className="admin-btn" disabled={busy} onClick={() => navigate([...history, page.resume])}>继续核对后续候选</button>}
        {page.next && <button className="admin-btn" disabled={busy} onClick={() => navigate([...history, page.next])}>下一页候选</button>}
      </div>
    </>}
  </section>;
}
