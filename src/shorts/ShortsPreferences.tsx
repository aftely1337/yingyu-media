import { useRef, useState } from "react";
import { SlidersHorizontal, X } from "lucide-react";
import { APIResponseError } from "@91/client";
import { client } from "@/client";
import { readLikedLast, saveLikedLast } from "./shortsRanking";
import type { QueuedShortsItem } from "./shortsFeed";

export function ShortsPreferences({ userId, item, failed, onRankingChange, onExpired }: {
  userId: number | null;
  item: QueuedShortsItem;
  failed: boolean;
  onRankingChange: () => void;
  onExpired: (token: string) => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);

  const [likedLast, setLikedLast] = useState(() => readLikedLast(userId));

  function changeRanking(enabled: boolean) {
    if (!saveLikedLast(userId, enabled)) {
      setMessage("浏览器无法保存排序偏好");
      return;
    }
    setLikedLast(enabled);
    onRankingChange();
    setMessage(enabled ? "已保存，下轮推荐生效" : "已恢复默认排序，下轮推荐生效");
  }

  async function submit(action: "less" | "reset") {
    if (action === "reset" && !window.confirm("清除本账号所有短视频已看与减少此类记录？点赞和普通历史会保留。")) return;
    setBusy(true);
    try {
      await client.v2.shortsFeedback(item.feedToken, item.feedCursor, action);
      if (action === "reset") window.location.reload();
      else setMessage("已保存，下轮推荐生效");
    } catch (error) {
      if (error instanceof APIResponseError && error.status === 410) onExpired(item.feedToken);
      else setMessage("保存失败，请刷新后重试");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="shorts-preferences" data-shorts-no-swipe="">
      <button type="button" className="shorts-header__icon-btn" aria-label="推荐偏好"
        title="推荐偏好" onClick={() => {
          setLikedLast(readLikedLast(userId));
          dialog.current?.showModal();
        }}>
        <SlidersHorizontal size={21} />
      </button>
      <dialog ref={dialog} aria-label="推荐偏好">
        <button type="button" aria-label="关闭" onClick={() => dialog.current?.close()}><X size={18} /></button>
        <strong>推荐偏好</strong>
        <p>本次停留前台有效播放满 5 秒算已看，且实际播放覆盖已知总时长的 80% 才算看完。重复片段只计一次，切走后重新计时。仅向本服务同步视频标识对应的观看档位和反馈，同账号跨设备共享，不写普通历史。</p>
        <p>新一轮推荐优先未看，参考点赞、看完和普通进度。库小会重播。随机不按偏好排序，仅喜欢只看自己点赞的视频。</p>
        <p>仅本浏览器当前账号生效。下轮推荐或重新进入推荐时，已赞视频可排在所有未点赞视频之后。</p>
        <button type="button" disabled={busy || !userId} onClick={() => changeRanking(!likedLast)}>
          {likedLast ? "已赞视频已后置 · 恢复默认排序" : "将已赞视频排在最后"}
        </button>
        <button type="button" disabled={busy} onClick={() => void submit("less")}>减少此类 · 当前作品及分类</button>
        <button type="button" disabled={busy} onClick={() => void submit("reset")}>清除短视频已看与减少此类记录</button>
        <div role="status">{message || (failed && "观看同步失败，刷新后重试")}</div>
      </dialog>
    </div>
  );
}
