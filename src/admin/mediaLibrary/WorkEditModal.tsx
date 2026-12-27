import { useCallback, useEffect, useMemo, useState } from "react";
import { ArrowLeft, ArrowRight, ImagePlus, RotateCcw, Save, Search } from "lucide-react";
import * as api from "../api";
import { useToast } from "@/components/ToastContext";
import { Modal } from "../Modal";
import { ConfirmModal } from "../ConfirmModal";
import {
  coverURL,
  errorMessage,
  formatBytes,
  isAbortError,
  mediaTypeLabel,
  thumbnailURL,
  WORK_FIELD_LABELS,
  workManualFieldLabel,
} from "./helpers";

type Props = {
  workId: string;
  onClose: () => void;
  onChanged: () => void;
};

type FormState = {
  title: string;
  category: string;
  treeCategory: string;
  subjectId: string;
  seriesId: string;
};

function formFromDetail(detail: api.AdminV2WorkDetail): FormState {
  return {
    title: detail.work.title,
    category: detail.work.category,
    treeCategory: detail.work.treeCategory,
    subjectId: detail.work.subject?.subjectId ?? "",
    seriesId: detail.work.series?.seriesId ?? "",
  };
}

const ITEM_PAGE_SIZE = 12;

export function WorkEditModal({ workId, onClose, onChanged }: Props) {
  const { show } = useToast();
  const [detail, setDetail] = useState<api.AdminV2WorkDetail | null>(null);
  const [form, setForm] = useState<FormState>({ title: "", category: "", treeCategory: "", subjectId: "", seriesId: "" });
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [resetConfirm, setResetConfirm] = useState(false);
  const [coverBusy, setCoverBusy] = useState("");
  const [coverFailed, setCoverFailed] = useState(false);

  const [subjects, setSubjects] = useState<api.AdminV2SubjectSummary[]>([]);
  const [series, setSeries] = useState<api.AdminV2SeriesOption[]>([]);

  const [items, setItems] = useState<api.AdminV2WorkItemList | null>(null);
  const [itemsLoading, setItemsLoading] = useState(false);
  const [itemQuery, setItemQuery] = useState("");
  const [appliedItemQuery, setAppliedItemQuery] = useState("");
  const [itemPage, setItemPage] = useState(1);

  const loadDetail = useCallback(async (signal?: AbortSignal) => {
    setLoading(true);
    setError("");
    try {
      const result = await api.getV2Work(workId, signal);
      setDetail(result);
      setForm(formFromDetail(result));
    } catch (e) {
      if (!isAbortError(e)) setError(errorMessage(e, "加载作品失败"));
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, [workId]);

  useEffect(() => {
    const controller = new AbortController();
    setDetail(null);
    setItems(null);
    setItemPage(1);
    setItemQuery("");
    setAppliedItemQuery("");
    void loadDetail(controller.signal);
    return () => controller.abort();
  }, [loadDetail]);

  useEffect(() => {
    const controller = new AbortController();
    void api.listV2Subjects({ pageSize: 100, sort: "title" }, controller.signal)
      .then((result) => setSubjects(result.items))
      .catch(() => undefined);
    void api.listV2Series("", controller.signal)
      .then((result) => setSeries(result.items))
      .catch(() => undefined);
    return () => controller.abort();
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    setItemsLoading(true);
    void api.listV2WorkItems(workId, {
      mediaType: "image",
      q: appliedItemQuery || undefined,
      sort: "order",
      page: itemPage,
      pageSize: ITEM_PAGE_SIZE,
    }, controller.signal)
      .then((result) => setItems(result))
      .catch((e) => {
        if (!isAbortError(e)) setItems(null);
      })
      .finally(() => {
        if (!controller.signal.aborted) setItemsLoading(false);
      });
    return () => controller.abort();
  }, [workId, appliedItemQuery, itemPage]);

  useEffect(() => {
    setCoverFailed(false);
  }, [detail?.override.revision, detail?.override.coverItemId, detail?.effectiveCoverItemId]);

  const manualFields = useMemo(() => new Set(detail?.override.manualFields ?? []), [detail]);
  const hasOverrides = (detail?.override.manualFields.length ?? 0) > 0;
  const coverVersion = detail
    ? `${detail.override.revision}-${detail.override.coverItemId ?? "default"}-${detail.effectiveCoverItemId ?? ""}`
    : "0";

  async function handleSave() {
    if (!detail || saving) return;
    const update: api.AdminV2WorkUpdate = {};
    if (form.title !== detail.work.title) update.title = form.title;
    if (form.category !== detail.work.category) update.category = form.category;
    if (form.treeCategory !== detail.work.treeCategory) update.treeCategory = form.treeCategory;
    if (form.subjectId !== (detail.work.subject?.subjectId ?? "")) update.subjectId = form.subjectId;
    if (form.seriesId !== (detail.work.series?.seriesId ?? "")) update.seriesId = form.seriesId;
    if (Object.keys(update).length === 0) {
      show("没有需要保存的修改", "info");
      return;
    }
    setSaving(true);
    try {
      const result = await api.updateV2Work(workId, update);
      setDetail(result);
      setForm(formFromDetail(result));
      show("作品修改已保存", "success");
      onChanged();
    } catch (e) {
      show(errorMessage(e, "保存失败"), "error");
    } finally {
      setSaving(false);
    }
  }

  async function handleResetField(field: string) {
    if (saving) return;
    setSaving(true);
    try {
      const result = await api.updateV2Work(workId, { resetFields: [field] });
      setDetail(result);
      setForm(formFromDetail(result));
      show(`已还原${workManualFieldLabel(field)}`, "success");
      onChanged();
    } catch (e) {
      show(errorMessage(e, "还原失败"), "error");
    } finally {
      setSaving(false);
    }
  }

  async function handleResetAll() {
    if (saving) return;
    setSaving(true);
    try {
      const result = await api.resetV2Work(workId);
      setDetail(result);
      setForm(formFromDetail(result));
      setResetConfirm(false);
      show("已恢复作品默认信息", "success");
      onChanged();
    } catch (e) {
      show(errorMessage(e, "恢复默认失败"), "error");
    } finally {
      setSaving(false);
    }
  }

  async function handleSetCover(itemId: string) {
    if (coverBusy) return;
    setCoverBusy(itemId);
    try {
      const result = await api.setV2WorkCover(workId, itemId);
      setDetail(result);
      show("封面已更新", "success");
      onChanged();
    } catch (e) {
      show(errorMessage(e, "设置封面失败"), "error");
    } finally {
      setCoverBusy("");
    }
  }

  async function handleClearCover() {
    if (coverBusy) return;
    setCoverBusy("clear");
    try {
      const result = await api.clearV2WorkCover(workId);
      setDetail(result);
      show("已恢复默认封面", "success");
      onChanged();
    } catch (e) {
      show(errorMessage(e, "清除封面失败"), "error");
    } finally {
      setCoverBusy("");
    }
  }

  const subjectOptions = useMemo(() => {
    const currentId = detail?.work.subject?.subjectId ?? "";
    if (!currentId || subjects.some((subject) => subject.subjectId === currentId)) return subjects;
    const current = detail?.work.subject;
    return current
      ? [{ subjectId: current.subjectId, subjectType: current.subjectType, displayName: current.displayName, author: "", topLevelTag: "", mainTag: "", workCount: 0, collectionCount: 0, itemCount: 0, itemBytes: 0, hasOverride: false, manualCreated: false, manualFields: [], revision: 0 }, ...subjects]
      : subjects;
  }, [subjects, detail]);

  const seriesOptions = useMemo(() => {
    const currentId = detail?.work.series?.seriesId ?? "";
    if (!currentId || series.some((option) => option.seriesId === currentId)) return series;
    const current = detail?.work.series;
    return current ? [{ seriesId: current.seriesId, title: current.title, workCount: 0 }, ...series] : series;
  }, [series, detail]);

  function fieldLabel(field: string) {
    const manual = manualFields.has(field);
    return (
      <span className="admin-media-field__label">
        <span>{WORK_FIELD_LABELS[field] ?? field}</span>
        {manual && (
          <>
            <span className="admin-media-badge is-manual">人工修改</span>
            <button
              type="button"
              className="admin-media-link"
              disabled={saving}
              onClick={() => void handleResetField(field)}
            >
              还原
            </button>
          </>
        )}
      </span>
    );
  }

  return (
    <>
      <Modal
        open
        title={detail ? `编辑作品 · ${detail.work.title}` : "编辑作品"}
        onClose={onClose}
        className="admin-modal--media-work"
        footer={
          <>
            <button type="button" className="admin-btn" onClick={onClose} disabled={saving}>关闭</button>
            <button
              type="button"
              className="admin-btn"
              onClick={() => setResetConfirm(true)}
              disabled={saving || loading || !detail || !hasOverrides}
            >
              <RotateCcw size={14} aria-hidden="true" />
              恢复全部默认
            </button>
            <button
              type="button"
              className="admin-btn is-primary"
              onClick={() => void handleSave()}
              disabled={saving || loading || !detail}
            >
              <Save size={14} aria-hidden="true" />
              {saving ? "保存中..." : "保存修改"}
            </button>
          </>
        }
      >
        {loading && <div className="admin-media-state">正在加载作品信息...</div>}
        {!loading && error && (
          <div className="admin-detail-error" role="alert">
            {error}
            <button type="button" className="admin-btn" onClick={() => void loadDetail()}>重试</button>
          </div>
        )}
        {!loading && detail && (
          <div className="admin-media-editor">
            <div className="admin-media-meta">
              <span className="admin-media-mono">{detail.work.workId}</span>
              <span className="admin-media-badge">{mediaTypeLabel(detail.work.kind)}</span>
              <span>{detail.work.itemCount} 个条目 · {formatBytes(detail.work.itemBytes)}</span>
              <span>版本 {detail.override.revision}</span>
              {detail.override.updatedAt && <span>最近修改 {detail.override.updatedBy || "管理员"} · {new Date(detail.override.updatedAt).toLocaleString("zh-CN")}</span>}
            </div>

            <section className="admin-media-section" aria-label="基础信息">
              <h3 className="admin-media-section__title">基础信息</h3>
              <div className="admin-media-form-grid">
                <label className="admin-media-field">
                  {fieldLabel("title")}
                  <input
                    className="admin-input"
                    value={form.title}
                    maxLength={200}
                    onChange={(event) => setForm((current) => ({ ...current, title: event.target.value }))}
                  />
                  <span className="admin-media-field__hint">默认：{detail.base.title || "—"}</span>
                </label>
                <label className="admin-media-field">
                  {fieldLabel("category")}
                  <input
                    className="admin-input"
                    value={form.category}
                    maxLength={64}
                    onChange={(event) => setForm((current) => ({ ...current, category: event.target.value }))}
                  />
                  <span className="admin-media-field__hint">默认：{detail.base.category || "—"}</span>
                </label>
                <label className="admin-media-field">
                  {fieldLabel("treeCategory")}
                  <input
                    className="admin-input"
                    value={form.treeCategory}
                    maxLength={64}
                    onChange={(event) => setForm((current) => ({ ...current, treeCategory: event.target.value }))}
                  />
                  <span className="admin-media-field__hint">默认：{detail.base.treeCategory || "—"}</span>
                </label>
                <label className="admin-media-field">
                  {fieldLabel("subjectId")}
                  <select
                    className="admin-input"
                    value={form.subjectId}
                    onChange={(event) => setForm((current) => ({ ...current, subjectId: event.target.value }))}
                  >
                    <option value="">未关联作者</option>
                    {subjectOptions.map((subject) => (
                      <option key={subject.subjectId} value={subject.subjectId}>
                        {subject.displayName}{subject.author && subject.author !== subject.displayName ? ` · ${subject.author}` : ""}
                      </option>
                    ))}
                  </select>
                  <span className="admin-media-field__hint">在“作者”页签可新建或编辑作者信息</span>
                </label>
                <label className="admin-media-field">
                  {fieldLabel("seriesId")}
                  <select
                    className="admin-input"
                    value={form.seriesId}
                    onChange={(event) => setForm((current) => ({ ...current, seriesId: event.target.value }))}
                  >
                    <option value="">未关联系列</option>
                    {seriesOptions.map((option) => (
                      <option key={option.seriesId} value={option.seriesId}>{option.title}</option>
                    ))}
                  </select>
                </label>
              </div>
            </section>

            <section className="admin-media-section" aria-label="封面">
              <h3 className="admin-media-section__title">
                封面
                {manualFields.has("cover") && <span className="admin-media-badge is-manual">人工封面</span>}
              </h3>
              <div className="admin-media-cover-layout">
                <div className="admin-media-cover-preview">
                  {detail.effectiveCoverItemId && !coverFailed ? (
                    <img
                      src={coverURL(workId, coverVersion)}
                      alt={`${detail.work.title} 封面`}
                      onError={() => setCoverFailed(true)}
                    />
                  ) : (
                    <div className="admin-media-cover-placeholder">
                      <ImagePlus size={22} aria-hidden="true" />
                      <span>{detail.effectiveCoverItemId ? "封面暂不可预览" : "暂无可用封面"}</span>
                    </div>
                  )}
                </div>
                <div className="admin-media-cover-info">
                  <p>仅可选用本作品内合规的图片条目作为封面；前台作品卡片与详情页会立即使用新封面。</p>
                  <dl className="admin-media-kv">
                    <div><dt>当前封面条目</dt><dd className="admin-media-mono">{detail.effectiveCoverItemId || "—"}</dd></div>
                    <div><dt>默认封面条目</dt><dd className="admin-media-mono">{detail.defaultCoverItemId || "—"}</dd></div>
                    <div><dt>可选封面</dt><dd>{detail.coverCandidateCount} 个合规图片</dd></div>
                  </dl>
                  {detail.override.coverItemId && (
                    <button
                      type="button"
                      className="admin-btn"
                      onClick={() => void handleClearCover()}
                      disabled={Boolean(coverBusy)}
                    >
                      <RotateCcw size={14} aria-hidden="true" />
                      {coverBusy === "clear" ? "处理中..." : "恢复默认封面"}
                    </button>
                  )}
                </div>
              </div>

              <div className="admin-media-cover-picker">
                <div className="admin-media-inline-search">
                  <Search size={14} aria-hidden="true" />
                  <input
                    className="admin-input"
                    placeholder="按文件名搜索图片条目"
                    value={itemQuery}
                    onChange={(event) => setItemQuery(event.target.value)}
                    onKeyDown={(event) => {
                      if (event.key === "Enter") {
                        setItemPage(1);
                        setAppliedItemQuery(itemQuery.trim());
                      }
                    }}
                  />
                  <button
                    type="button"
                    className="admin-btn"
                    onClick={() => {
                      setItemPage(1);
                      setAppliedItemQuery(itemQuery.trim());
                    }}
                  >
                    搜索
                  </button>
                </div>
                {itemsLoading && <div className="admin-media-state">正在加载图片条目...</div>}
                {!itemsLoading && items && items.items.length === 0 && (
                  <div className="admin-media-state">没有符合条件的图片条目</div>
                )}
                {!itemsLoading && items && items.items.length > 0 && (
                  <>
                    <div className="admin-media-cover-grid">
                      {items.items.map((item) => {
                        const selected = detail.override.coverItemId === item.itemId;
                        const effective = detail.effectiveCoverItemId === item.itemId;
                        return (
                          <div key={item.itemId} className={`admin-media-cover-card${effective ? " is-current" : ""}`}>
                            <div className="admin-media-cover-card__thumb">
                              <img src={thumbnailURL(workId, item.itemId)} alt="" loading="lazy" decoding="async" />
                            </div>
                            <div className="admin-media-cover-card__meta">
                              <span className="admin-media-cover-card__name" title={item.fileName}>{item.fileName}</span>
                              <span>{formatBytes(item.sizeBytes)} · 顺序 {item.order + 1}</span>
                              {!item.coverEligible && <span className="admin-media-badge is-muted">不可作封面</span>}
                            </div>
                            <button
                              type="button"
                              className={`admin-btn admin-btn--small${effective ? "" : " is-primary"}`}
                              disabled={!item.coverEligible || Boolean(coverBusy) || selected}
                              onClick={() => void handleSetCover(item.itemId)}
                            >
                              {selected ? "已设封面" : coverBusy === item.itemId ? "设置中..." : effective ? "当前封面" : "设为封面"}
                            </button>
                          </div>
                        );
                      })}
                    </div>
                    {items.totalPages > 1 && (
                      <nav className="admin-media-pager" aria-label="封面候选分页">
                        <button type="button" className="admin-btn admin-btn--small" disabled={itemPage <= 1} onClick={() => setItemPage((page) => Math.max(1, page - 1))}>
                          <ArrowLeft size={14} aria-hidden="true" /> 上一页
                        </button>
                        <span>第 {items.page} / {items.totalPages} 页 · 共 {items.total} 张图片</span>
                        <button type="button" className="admin-btn admin-btn--small" disabled={itemPage >= items.totalPages} onClick={() => setItemPage((page) => Math.min(items.totalPages, page + 1))}>
                          下一页 <ArrowRight size={14} aria-hidden="true" />
                        </button>
                      </nav>
                    )}
                  </>
                )}
              </div>
            </section>

            <section className="admin-media-section" aria-label="所属合集">
              <h3 className="admin-media-section__title">所属合集</h3>
              {detail.collections.length === 0 ? (
                <div className="admin-media-state">该作品暂未加入任何合集</div>
              ) : (
                <div className="admin-media-chips">
                  {detail.collections.map((collection) => (
                    <span key={collection.collectionId} className="admin-media-chip">
                      {collection.title}
                      <small>{collection.kind}</small>
                    </span>
                  ))}
                </div>
              )}
            </section>
          </div>
        )}
      </Modal>
      <ConfirmModal
        open={resetConfirm}
        title="恢复作品默认信息"
        message="将清除该作品的全部人工修改（标题、分类、作者、系列与封面），恢复为导入时的默认值。不会删除或移动任何真实文件。"
        confirmText="恢复默认"
        loading={saving}
        onCancel={() => setResetConfirm(false)}
        onConfirm={() => void handleResetAll()}
      />
    </>
  );
}
