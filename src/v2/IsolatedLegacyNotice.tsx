import { siteName } from "@/brand";
import { Link } from "react-router";

export type IsolatedLegacyPage = "list" | "video" | "upload";

const COPY: Record<IsolatedLegacyPage, { title: string; description: string; hint: string }> = {
  list: {
    title: "旧版视频列表在隔离预览中不可用",
    description: "隔离预览只开放只读的本地媒体库，旧版 /list 列表及其接口未开放。",
    hint: "请返回首页或进入作品库，继续浏览已纳入本地媒体库的可见作品。",
  },
  video: {
    title: "旧版视频详情页在隔离预览中不可用",
    description: "隔离预览不开放旧版 /video/:id 详情、播放和媒体接口，当前旧版视频链接不会加载。",
    hint: "请返回首页或进入作品库，打开可见作品后继续浏览。",
  },
  upload: {
    title: "隔离预览未开放上传",
    description: "上传、外部下载以及写入旧版媒体目录的操作在隔离预览中已关闭。",
    hint: "请返回首页或作品库浏览本地作品；管理员可在后台“媒体库”的测试目录入库中验证本地入库。",
  },
};

export default function IsolatedLegacyNotice({ page }: { page: IsolatedLegacyPage }) {
  const copy = COPY[page];
  return (
    <div className="v2-root">
      <main className="v2-isolated-legacy" id="v2-main">
        <header className="v2-isolated-legacy__top">
          <Link className="v2-isolated-legacy__brand" to="/" aria-label={siteName + " 私人媒体库首页"}>
            {siteName} · 私人媒体库
          </Link>
          <span className="v2-isolated-legacy__badge">隔离预览 · 功能受限</span>
        </header>
        <section
          className="v2-empty"
          aria-labelledby="isolated-legacy-title"
          data-isolated-legacy-notice={page}
        >
          <h1 id="isolated-legacy-title">{copy.title}</h1>
          <p>{copy.description}</p>
          <p className="v2-isolated-legacy__hint">{copy.hint}</p>
          <div className="v2-empty__actions">
            <Link className="v2-button v2-button--primary" to="/">返回首页</Link>
            <Link className="v2-button v2-button--outline" to="/library">浏览本地作品</Link>
          </div>
        </section>
      </main>
    </div>
  );
}
