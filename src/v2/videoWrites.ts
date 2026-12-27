import { useSyncExternalStore } from "react";
import type { V2VideoProgress, V2VideoWork } from "@91/client";
import { client } from "@/client";
import { clearProgressOverride, recordProgressOverride } from "./progressOverrides";

type Write = {
  writeId: string;
  progress: V2VideoProgress;
  keepalive: boolean;
  expires: number;
  resolve: (saved?: V2VideoProgress) => void;
  reject: (error: unknown) => void;
};

type Work = {
  clock: number;
  running?: Write;
  pending: Write[];
  waiting: Map<string, Write>;
  confirmed: Map<string, V2VideoProgress>;
  warning: string;
  conflict: boolean;
};

// One instance per authenticated history epoch. A work has one server clock,
// but a later position can supersede only another intent for the same episode.
export class VideoWrites {
  private works = new Map<string, Work>();
  private listeners = new Set<() => void>();
  private version = 0;
  private active = true;

  constructor(readonly userId: number, readonly epoch: number) {}

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };
  snapshot = () => this.version;

  private publish() {
    this.version++;
    this.listeners.forEach(listener => listener());
  }

  // A document may disappear before the current response reaches JS. Hand
  // off every unsent episode in a single conditional keepalive request.
  private flush = () => {
    for (const [id, work] of this.works) {
      if (!work.running || !work.waiting.size) continue;
      const queued = [...work.waiting.values()];
      const last = queued.pop()!;
      work.pending.push(work.running, ...queued);
      work.running.resolve();
      for (const write of queued) write.resolve();
      work.waiting.clear();
      last.keepalive = true;
      work.waiting.set(last.progress.itemId, last);
      void this.drain(id, work);
    }
  };

  activate() {
    this.active = true;
    if (typeof window !== "undefined") {
      window.addEventListener("pagehide", this.flush);
    }
    return () => {
      this.active = false;
      if (typeof window !== "undefined") {
        window.removeEventListener("beforeunload", this.flush);
        window.removeEventListener("pagehide", this.flush);
      }
      for (const [id, work] of this.works) {
        for (const write of work.waiting.values()) write.resolve();
        for (const item of work.confirmed.keys()) clearProgressOverride(id, item);
      }
      this.works.clear();
    };
  }

  hasConflict(id: string) { return this.works.get(id)?.conflict ?? false; }
  warning(id: string) { return this.works.get(id)?.warning ?? ""; }

  // Only merge into episodes returned by the currently authorized GET.
  merge(data: V2VideoWork, opening = false): V2VideoWork {
    const work = this.works.get(data.workId);
    if (!work) return data;
    if (opening && !work.running) {
      const serverClock = data.episodes.reduce((n, e) => Math.max(n, e.progress.revision), 0);
      if (serverClock > work.clock || work.pending.some(write => write.expires <= Date.now())) work.pending = [];
      work.clock = Math.max(serverClock, work.clock);
      work.conflict = false;
    }
    const pending = new Map<string, V2VideoProgress>();
    if (opening || work.running) {
      for (const { progress } of work.pending) pending.set(progress.itemId, progress);
    }
    const episodes = data.episodes.map(episode => {
      const id = episode.itemId;
      const current = work.running?.progress;
      const progress = work.waiting.get(id)?.progress ?? (current?.itemId === id ? current : pending.get(id))
        ?? work.confirmed.get(id);
      return progress && progress.revision > episode.progress.revision ? { ...episode, progress } : episode;
    });
    return { ...data, episodes };
  }

  save(progress: V2VideoProgress, keepalive: boolean): Promise<V2VideoProgress | undefined> {
    const { workId, itemId } = progress;
    if (!this.active) return Promise.resolve(undefined);
    let work = this.works.get(workId);
    if (!work) {
      // Bound the number of work snapshots even in a long-lived tab.
      if (this.works.size >= 32) {
        const idle = [...this.works].find(([, entry]) => !entry.running);
        if (!idle) return Promise.reject(new Error("Too many pending video saves"));
        for (const item of idle[1].confirmed.keys()) clearProgressOverride(idle[0], item);
        this.works.delete(idle[0]);
      }
      work = { clock: progress.revision - 1, pending: [], waiting: new Map(), confirmed: new Map(), warning: "", conflict: false };
      this.works.set(workId, work);
    }
    if (work.conflict) return Promise.reject(new Error(work.warning));
    if (!work.running && work.pending.some(write => write.expires <= Date.now())) work.pending = [];
    const lane = work;
    return new Promise((resolve, reject) => {
      lane.waiting.get(itemId)?.resolve();
      lane.waiting.delete(itemId);
      if (lane.waiting.size + lane.pending.length >= 32) {
        lane.warning = "进度保存繁忙，请稍后重试";
        this.publish();
        reject(new Error(lane.warning));
        return;
      }
      const writeId = Array.from(crypto.getRandomValues(new Uint8Array(16)), byte => byte.toString(16).padStart(2, "0")).join("");
      lane.waiting.set(itemId, { writeId, progress, keepalive, expires: Date.now() + 12000, resolve, reject });
      if (!lane.running) void this.drain(workId, lane);
      else if (typeof window !== "undefined") window.addEventListener("beforeunload", this.flush);
    });
  }

  private async drain(id: string, work: Work) {
    while (work.waiting.size && this.works.get(id) === work) {
      const entry = work.waiting.values().next().value!;
      const { itemId, positionMs, durationMs } = entry.progress;
      work.waiting.delete(itemId);
      work.running = entry;
      // Keep unrelated pages eligible for BFCache when there is no unsent work.
      if (typeof window !== "undefined" && ![...this.works.values()].some(other => other.waiting.size)) {
        window.removeEventListener("beforeunload", this.flush);
      }
      try {
        const remaining = entry.expires - Date.now();
        if (remaining <= 0) throw new Error("Video progress save expired");
        const pending = work.pending.map(({ writeId, progress }) => ({
          writeId, itemId: progress.itemId, positionMs: progress.positionMs, durationMs: progress.durationMs,
        }));
        const saved = await client.v2.saveVideoProgress(id, itemId, {
          positionMs, durationMs, revision: work.clock + pending.length + 1, historyEpoch: this.epoch,
          writeId: entry.writeId, ...(pending.length ? { pending } : {}),
        }, {
          keepalive: entry.keepalive, userId: this.userId,
          signal: AbortSignal.timeout(Math.min(8000, remaining)),
        });
        if (this.works.get(id) !== work || work.running !== entry) return entry.resolve();
        for (const [index, previous] of work.pending.entries()) {
          const progress = { ...previous.progress, revision: work.clock + index + 1 };
          work.confirmed.set(progress.itemId, progress);
        }
        work.pending = [];
        work.clock = saved.revision;
        work.confirmed.set(itemId, saved);
        if (!work.waiting.has(itemId)) recordProgressOverride(saved);
        work.warning = "";
        entry.resolve(work.waiting.has(itemId) ? undefined : saved);
      } catch (error) {
        if (this.works.get(id) !== work || work.running !== entry) return entry.resolve();
        const status = (error as { status?: number })?.status;
        // A transport failure cannot tell us whether SQLite committed. The
        // next intent may carry this predecessor, never assume it failed.
        if ((!status || status >= 500) && entry.expires > Date.now() && work.pending.length < 32) {
          work.pending.push(entry);
        } else {
          work.pending = [];
        }
        work.conflict = status === 409;
        work.warning = work.conflict ? "其他设备已更新进度，请重新打开播放器" : "进度保存失败，请检查网络后重试";
        entry.reject(error);
        if (work.conflict) {
          // No pending intent may advance over another client's revision.
          for (const waiting of work.waiting.values()) waiting.reject(error);
          work.waiting.clear();
          // Refresh the badges in place. A player opened in the meantime
          // owns its own GET and must not inherit this late response.
          void client.v2.videoWork(id).then(data => {
            if (this.works.get(id) !== work || !work.conflict) return;
            for (const { itemId, progress } of data.episodes) {
              if (progress.saved) work.confirmed.set(itemId, progress);
            }
            this.publish();
          }, () => { /* keep the conflict warning */ });
        }
      }
      work.running = undefined;
      if (!work.waiting.size) this.publish();
    }
  }
}

const subscribe = () => () => {};
const snapshot = () => 0;
export function useVideoWriteVersion(writes: VideoWrites | null) {
  return useSyncExternalStore(writes?.subscribe ?? subscribe, writes?.snapshot ?? snapshot);
}
