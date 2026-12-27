import { BookOpen, Check, CheckCircle2, ImageOff, LoaderCircle, Play, RotateCcw } from "lucide-react";
import type { V2Comic, V2ComicProgress } from "@91/client";
import { errorMessage } from "./hooks";
import { chapterForGlobal, comicPercent, isChapterComplete } from "./comicReaderModel";

type OpenReaderOptions = { fromStart?: boolean; chapterId?: string; originId?: string };

type ComicPanelProps = {
  comic: V2Comic | null;
  progress: V2ComicProgress | null;
  loading: boolean;
  error: unknown;
  onRetry: () => void;
  onOpenReader: (options?: OpenReaderOptions) => void;
};

function evidenceLabel(evidence: string): string {
  return evidence === "chapter_directories" ? "按章节目录标记" : "单卷自然排序";
}

function actionLabel(comic: V2Comic, progress: V2ComicProgress | null): { label: string; mode: "resume" | "start" | "restart"; fromStart: boolean } {
  if (comic.totalPages <= 0) return { label: "暂无可阅读页面", mode: "start", fromStart: true };
  if (progress?.saved && !progress.finished) {
    return { label: `继续阅读 · 第 ${progress.globalIndex + 1} 页`, mode: "resume", fromStart: false };
  }
  if (progress?.finished) return { label: "重新阅读", mode: "restart", fromStart: true };
  return { label: "开始阅读", mode: "start", fromStart: true };
}

function ProgressLine({ comic, progress }: { comic: V2Comic; progress: V2ComicProgress | null }) {
  if (!progress?.saved) {
    return (
      <div className="v2-comic-progress" id="work-comic-progress" data-saved="false">
        <span className="v2-comic-progress__dot" aria-hidden="true" />
        <div>
          <b>尚未开始阅读</b>
          <p>打开连续阅读器后，会按当前账号保存所在章节与页码。</p>
        </div>
      </div>
    );
  }
  const chapterTitle = comic.chapters.find((chapter) => chapter.chapterId === progress.chapterId)?.title
    ?? comic.chapters[progress.chapterIndex]?.title
    ?? "";
  return (
    <div className="v2-comic-progress is-saved" id="work-comic-progress" data-saved="true" data-finished={progress.finished ? "true" : "false"}>
      <span className="v2-comic-progress__dot" aria-hidden="true" />
      <div>
        <b>
          {progress.finished ? "已读完" : "上次读到"} · 第 {progress.globalIndex + 1} / {progress.totalPages} 页
          {progress.finished && <CheckCircle2 size={14} aria-hidden="true" />}
        </b>
        <p>{chapterTitle ? `${chapterTitle} · ` : ""}已读 {progress.percent}%</p>
      </div>
      <span className="v2-comic-progress__bar" aria-hidden="true">
        <span style={{ width: `${progress.percent}%` }} />
      </span>
    </div>
  );
}

function ChapterList({
  comic,
  progress,
  idPrefix,
  onOpenReader,
}: {
  comic: V2Comic;
  progress: V2ComicProgress | null;
  idPrefix: string;
  onOpenReader: (options?: OpenReaderOptions) => void;
}) {
  const globalIndex = progress?.saved ? progress.globalIndex : -1;
  const finished = Boolean(progress?.finished);
  const activeChapter = globalIndex >= 0 ? chapterForGlobal(comic.chapters, globalIndex) : null;
  return (
    <div className="v2-comic-chapters" id={`${idPrefix}-chapter-list`} aria-label="漫画章节">
      {comic.chapters.map((chapter) => {
        const complete = isChapterComplete(chapter, globalIndex, finished);
        const current = activeChapter?.chapterId === chapter.chapterId && !finished;
        return (
          <button
            key={chapter.chapterId}
            type="button"
            id={`${idPrefix}-chapter-${chapter.index}`}
            data-chapter-id={chapter.chapterId}
            className={`v2-comic-chapter${current ? " is-current" : ""}${complete ? " is-read" : ""}`}
            onClick={() => onOpenReader({ chapterId: chapter.chapterId, originId: `${idPrefix}-chapter-${chapter.index}` })}
          >
            <span className="v2-comic-chapter__index">
              {comic.chapters.length > 1 ? String(chapter.index + 1).padStart(2, "0") : "卷"}
            </span>
            <span className="v2-comic-chapter__copy">
              <b>{chapter.title}</b>
              <em>
                {chapter.pageCount} 页 · 从第 {chapter.startPage + 1} 页开始
                {current ? " · 上次读到这里" : ""}
              </em>
            </span>
            {complete ? (
              <span className="v2-comic-chapter__state"><Check size={13} aria-hidden="true" /> 已读</span>
            ) : (
              <span className="v2-comic-chapter__go"><Play size={12} aria-hidden="true" /> 阅读</span>
            )}
          </button>
        );
      })}
    </div>
  );
}

function ComicState({
  loading,
  error,
  onRetry,
  idPrefix,
}: {
  loading: boolean;
  error: unknown;
  onRetry: () => void;
  idPrefix: string;
}) {
  if (error) {
    return (
      <div className="v2-comic-error" id={`${idPrefix}-error`} role="alert">
        <ImageOff size={17} aria-hidden="true" />
        <div>
          <b>章节信息读取失败</b>
          <p>{errorMessage(error)}</p>
        </div>
        <button type="button" id={`${idPrefix}-retry`} className="v2-button v2-button--outline v2-button--sm" onClick={onRetry}>
          <RotateCcw size={13} aria-hidden="true" /> 重试
        </button>
      </div>
    );
  }
  if (loading) {
    return (
      <div className="v2-comic-loading" id={`${idPrefix}-loading`} role="status">
        <LoaderCircle size={17} className="v2-spin" aria-hidden="true" /> 正在读取章节与页序…
      </div>
    );
  }
  return null;
}

function ComicEvidence({ comic }: { comic: V2Comic }) {
  return (
    <div className="v2-comic-evidence" id="work-comic-evidence" data-evidence={comic.evidence}>
      <span className="v2-comic-evidence__badge">{evidenceLabel(comic.evidence)}</span>
      <p>{comic.evidenceNote}</p>
    </div>
  );
}

export function ComicOverviewCard({
  comic,
  progress,
  loading,
  error,
  onRetry,
  onOpenReader,
  onSelectTab,
}: ComicPanelProps & { onSelectTab: (tab: "comic") => void }) {
  const action = comic ? actionLabel(comic, progress) : null;
  return (
    <section className="v2-overview-card v2-comic-overview" id="work-comic-overview" aria-labelledby="work-comic-overview-title">
      <div className="v2-overview-card__head">
        <div>
          <div className="v2-eyebrow">COMIC · 漫画阅读</div>
          <h3 id="work-comic-overview-title">章节与阅读进度</h3>
        </div>
        {comic && (
          <span className="v2-overview-card__total">
            {comic.chapters.length > 1 ? `${comic.chapters.length} 章` : "全一卷"} · {comic.totalPages} 页
          </span>
        )}
      </div>

      <ComicState loading={loading} error={error} onRetry={onRetry} idPrefix="work-comic-overview" />
      {comic && !error && (
        <>
          <ComicEvidence comic={comic} />
          {comic.totalPages > 0 ? (
            <>
              <ProgressLine comic={comic} progress={progress} />
              <div className="v2-comic-actions">
                <button
                  type="button"
                  id="work-comic-overview-read"
                  className="v2-button v2-button--primary"
                  data-mode={action?.mode}
                  onClick={() => onOpenReader({ fromStart: action?.fromStart, originId: "work-comic-overview-read" })}
                >
                  <BookOpen size={15} aria-hidden="true" /> {action?.label}
                </button>
                <button
                  type="button"
                  id="work-comic-tab-link"
                  className="v2-button v2-button--outline"
                  onClick={() => onSelectTab("comic")}
                >
                  查看漫画页签
                </button>
              </div>
              <ChapterList comic={comic} progress={progress} idPrefix="work-comic-overview" onOpenReader={onOpenReader} />
              <p className="v2-section-note">
                页码与章节来自入库时的真实目录与文件页序；阅读进度按当前账号保存，换设备或重新导入后仍可继续。
              </p>
            </>
          ) : (
            <div className="v2-overview-empty" id="work-comic-empty">
              <BookOpen size={16} aria-hidden="true" />
              <div>
                <b>暂无可阅读的图片页</b>
                <p>{comic.evidenceNote || "该作品暂无可阅读的图片条目，因此不会生成章节或页面。"}</p>
              </div>
            </div>
          )}
        </>
      )}
    </section>
  );
}

export function ComicReaderPanel({
  comic,
  progress,
  loading,
  error,
  onRetry,
  onOpenReader,
}: ComicPanelProps) {
  const action = comic ? actionLabel(comic, progress) : null;
  const percent = comic && progress?.saved ? comicPercent(progress.globalIndex, comic.totalPages) : 0;
  return (
    <section className="v2-comic-reader-panel" id="work-comic-tab-panel" aria-labelledby="work-comic-tab-title">
      <div className="v2-comic-reader-panel__head">
        <div>
          <div className="v2-eyebrow">READER · 连续阅读</div>
          <h3 id="work-comic-tab-title">按章节连续阅读</h3>
        </div>
        {comic && (
          <span className="v2-comic-reader-panel__stat" id="work-comic-tab-stat">
            {comic.chapters.length > 1 ? `${comic.chapters.length} 章` : "全一卷"} · {comic.totalPages} 页
            {progress?.saved ? ` · 已读 ${percent}%` : ""}
          </span>
        )}
      </div>

      <ComicState loading={loading} error={error} onRetry={onRetry} idPrefix="work-comic-tab" />
      {comic && !error && (
        <>
          <ComicEvidence comic={comic} />
          {comic.totalPages > 0 ? (
            <>
              <div className="v2-comic-reader-panel__body">
                <ProgressLine comic={comic} progress={progress} />
                <div className="v2-comic-actions">
                  <button
                    type="button"
                    id="work-comic-tab-read"
                    className="v2-button v2-button--primary"
                    data-mode={action?.mode}
                    onClick={() => onOpenReader({ fromStart: action?.fromStart, originId: "work-comic-tab-read" })}
                  >
                    <BookOpen size={15} aria-hidden="true" /> {action?.label}
                  </button>
                </div>
                <ChapterList comic={comic} progress={progress} idPrefix="work-comic-tab" onOpenReader={onOpenReader} />
              </div>
              <p className="v2-section-note">
                连续阅读器按窗口按需加载页面，长篇不会一次截断；关闭或返回时保存当前页。下方保留图片条目与缩略图，可继续使用单图查看器。
              </p>
            </>
          ) : (
            <div className="v2-overview-empty" id="work-comic-tab-empty">
              <BookOpen size={16} aria-hidden="true" />
              <div>
                <b>暂无可阅读的图片页</b>
                <p>{comic.evidenceNote || "该作品暂无可阅读的图片条目。"}</p>
              </div>
            </div>
          )}
        </>
      )}
    </section>
  );
}
