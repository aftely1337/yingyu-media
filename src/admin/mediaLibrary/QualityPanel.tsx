import { useEffect, useRef, useState } from "react";
import { checkV2Quality, type AdminQualityBatch } from "../api";

import { useIsolatedPreview } from "@/lib/isolatedPreview";
import { DuplicatePanel } from "./DuplicatePanel";

const PAIR_PREVIEW_LIMIT = 6;

type Review = "已复核" | "已忽略";

export function QualityPanel({ active, userId }: { active: boolean; userId: number }) {
  const iso = useIsolatedPreview();
  const controller = useRef<AbortController | null>(null);
  const [batch, setBatch] = useState<AdminQualityBatch | null>(null);
  const [cursor, setCursor] = useState("");
  const [compare, setCompare] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const storageKey = `v2:quality:${userId}`;
  const [reviews, setReviews] = useState<Record<string, Review>>(() => {
    try { return JSON.parse(localStorage.getItem(storageKey) || "{}") ?? {}; }
    catch { return {}; }
  });
  useEffect(() => () => controller.current?.abort(), [active]);

  function mark(key: string, value?: Review) {
    const next = { ...reviews };
    if (value) next[key] = value;
    else delete next[key];
    setReviews(next);
    try { localStorage.setItem(storageKey, JSON.stringify(next)); }
    catch { setMessage("无法写入浏览器，标记仅本次有效"); }
  }

  async function run(after: string) {
    if (!active || controller.current) return;
    const request = new AbortController();
    controller.current = request;
    setBusy(true);
    setMessage("正在只读检查，可随时取消…");
    try {
      const result = await checkV2Quality(after, request.signal, compare);
      if (request.signal.aborted) return;
      setBatch(result);
      setExpanded(false);
      setCursor(after);
      setMessage("");
    } catch {
      setMessage("检查失败或超时，请稍后重试");
    } finally {
      if (request.signal.aborted) setMessage("已取消，保留上次结果");
      controller.current = null;
      setBusy(false);
    }
  }

  const coverage = batch?.coverage;
  const videos = coverage ? coverage.frames + coverage.bytesOnly + coverage.fullOnly + coverage.failed : 0;
  const candidates = batch?.items.filter(item => item.pair) ?? [];
  const pairs = candidates.length;
  const canExpand = !!coverage && pairs > PAIR_PREVIEW_LIMIT;
  const preview = new Set(candidates.slice(0, PAIR_PREVIEW_LIMIT));
  const visibleItems = canExpand && !expanded
    ? batch?.items.filter(item => !item.pair || preview.has(item))
    : batch?.items;

  return <section aria-label="资源质量">
    {active && iso.status === "ready" && !iso.isolated && <DuplicatePanel />}
    <h3>单批质量检查</h3>
    <p>每批最多 12 条，只读检查。复核和忽略标记仅保存在当前浏览器。</p>
    <label>
      <input type="checkbox" checked={compare} disabled={busy} onChange={event => setCompare(event.target.checked)} />
      对照本地视频（满 8 秒尝试抽取 8 帧，超过 8 MiB 仅支持部分 MP4）
    </label>
    <div className="admin-media-toolbar">
      <button className="admin-btn" disabled={busy} onClick={() => void run("")}>{batch ? "从头检查" : "检查首批"}</button>
      {batch && <button className="admin-btn" disabled={busy} onClick={() => void run(cursor)}>重查本批</button>}
      {batch?.next && <button className="admin-btn" disabled={busy} onClick={() => void run(batch.next)}>检查下一批</button>}
      {busy && <button className="admin-btn" onClick={() => controller.current?.abort()}>取消</button>}
      {message && <span role="status">{message}</span>}
    </div>
    {batch && <div role="status">
      <p>本批 {batch.checked} 个可见媒体 · {pairs} 对候选 · {batch.items.length} 条提示{batch.next ? "" : " · 已到末尾"} · 跨批未比较</p>
      {coverage && <p>
        视频可比画面 {coverage.frames} · 仅字节抽样 {coverage.bytesOnly}
        {coverage.fullOnly > 0 && " · 仅全文比对 " + coverage.fullOnly} · 未识别或失败 {coverage.failed}
      </p>}
      {coverage && videos < 2 && <p>{videos ? "本批只有 1 个视频，无法成对比较。" : "本批没有可对照的视频。"}</p>}
      {coverage && videos >= 2 && coverage.frames < 2 && <p>可比画面不足两项，无法判断转码重复。</p>}
      {canExpand && (
        <button className="admin-btn" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
          {expanded ? "收起候选，仅显示前 " + PAIR_PREVIEW_LIMIT + " 对" : "已显示前 " + PAIR_PREVIEW_LIMIT + " 对，展开全部 " + pairs + " 对候选"}
        </button>
      )}
      {!pairs && <p>未发现候选不代表没有重复。</p>}
    </div>}
    {!!visibleItems?.length && <div className="admin-table-wrap"><table className="admin-table admin-media-table">
      <thead><tr><th>级别</th><th>条目</th><th>问题与依据</th><th>人工复核</th></tr></thead>
      <tbody>{visibleItems.map(item => {
        const key = JSON.stringify(item.pair ? [item.kind, item.evidence, item.pair] : [item.workId, item.itemId, item.kind, item.evidence]);
        const state = reviews[key];
        return <tr key={key}>
          <td data-label="级别">{item.level}</td>
          <td data-label="条目">{item.pair ? item.pair.map(media => <div key={media.itemId} style={{ overflowWrap: "anywhere" }}>
            <strong>{media.name}</strong> · {media.size.toLocaleString()} 字节
            {" · "}{media.seconds ? media.seconds.toFixed(2) + " 秒" : "时长未知"}
            {" · "}{media.width && media.height ? media.width + " × " + media.height : "尺寸未知"}
            <br /><small>{media.workId} · {media.itemId}</small>
          </div>) : <>{item.name}<br /><small>{item.workId} · {item.itemId}</small></>}</td>
          <td data-label="依据"><strong>{item.kind}</strong><br />{item.evidence}</td>
          <td data-label="复核">{state ? <>{state} <button className="admin-btn" onClick={() => mark(key)}>撤销</button></> : <>
            <button className="admin-btn" onClick={() => mark(key, "已复核")}>已复核</button>
            <button className="admin-btn" onClick={() => mark(key, "已忽略")}>忽略</button>
          </>}</td>
        </tr>;
      })}</tbody>
    </table></div>}
  </section>;
}
