import { Link } from "react-router";
import { ArrowLeft, ShieldCheck, Wrench } from "lucide-react";
import { DETAIL_GAPS } from "./detailState";
import { usePageTitle } from "./hooks";

const API_ROWS: { endpoint: string; state: string; note: string }[] = [
  { endpoint: "/api/v2/home", state: "已接入", note: "首页聚合：规则推荐、海报、统计、继续观看与收藏状态（鉴权、private no-store、按用户隔离）" },
  { endpoint: "/api/works", state: "已接入", note: "作品列表、搜索、分类与类型筛选、排序分页" },
  { endpoint: "/api/works/{id}", state: "已接入", note: "作品概览、内容构成、关联与来源、父子关系；仅返回已启用在线源的来源记录" },
  { endpoint: "/api/works/{id}/items", state: "已接入", note: "条目列表、类型筛选、排序分页与条目总数" },
  { endpoint: "/api/collections", state: "已接入", note: "合集列表与成员数量统计" },
  { endpoint: "/api/collections/{id}", state: "已接入", note: "合集详情、直属文件与成员导航" },
  { endpoint: "/api/subjects", state: "已接入", note: "作者与来源目录、类型筛选与作品数量" },
  { endpoint: "/api/subjects/{id}", state: "已接入", note: "作者或来源详情及其作品" },
  { endpoint: "/api/series", state: "已接入", note: "系列列表与作品数量" },
  { endpoint: "/api/series/{id}", state: "已接入", note: "系列详情及其作品" },
  { endpoint: "/api/works/{id}/cover", state: "已接入", note: "作品封面：可见图片缩略图，缺失或损坏时回退" },
  { endpoint: "/api/works/{id}/items/{itemId}/original", state: "已接入", note: "图片原图：稳定 ID、鉴权与准入检查、只读根目录" },
  { endpoint: "/api/works/{id}/items/{itemId}/thumbnail", state: "已接入", note: "图片缩略图：有界内存缓存与解码限制" },
  { endpoint: "/api/favorites/images", state: "已接入", note: "当前用户的图片收藏列表（分页，按用户隔离）" },
  { endpoint: "/api/works/{id}/items/{itemId}/favorite", state: "已接入", note: "图片收藏写入 / 取消（PUT / DELETE，仅图片条目）" },
  { endpoint: "/api/works/{id}/comic", state: "已接入", note: "漫画章节、总页数、页序证据与自然排序说明" },
  { endpoint: "/api/works/{id}/comic/pages", state: "已接入", note: "漫画页面窗口：offset / limit 按需加载，长篇不截断" },
  { endpoint: "/api/works/{id}/comic/progress", state: "已接入", note: "当前用户阅读进度读取 / 写入（revision 单调防覆盖）" },
  { endpoint: "/api/comics/progress", state: "已接入", note: "当前用户阅读记录列表（分页，按最近阅读排序）" },
  { endpoint: "/api/works/{id}/video", state: "已接入", note: "视频选集、稳定条目 ID 与当前用户逐集播放进度" },
  { endpoint: "/api/works/{id}/items/{itemId}/video/progress", state: "已接入", note: "单集播放进度读取 / 写入（作品级 revision 单调防旧请求覆盖）" },
  { endpoint: "/api/videos/progress", state: "已接入", note: "当前用户视频播放记录列表（分页，按最近播放排序）" },
  { endpoint: "/api/works/{id}/items/{itemId}/playback", state: "已接入", note: "播放源清单（原画 / 兼容副本），只返回站内地址" },
  { endpoint: "/api/works/{id}/items/{itemId}/playback/prepare", state: "已接入", note: "准备兼容副本，复用 ffprobe 探测与 ffmpeg 转码链路" },
  { endpoint: "/p/v2/{id}/{itemId}", state: "已接入", note: "鉴权视频流：原画 / 兼容副本，支持 HEAD 与 Range 206，private no-store" },
  { endpoint: "/api/favorites", state: "已接入", note: "统一收藏列表：作品与图片同一事实来源，类型筛选、分页与计数，按用户隔离" },
  { endpoint: "/api/works/{id}/favorite", state: "已接入", note: "作品收藏读取 / 写入 / 取消（GET / PUT / DELETE，校验作品可见性）" },
  { endpoint: "/api/history", state: "已接入", note: "当前用户统一历史读取 / 记录 / 清空；清空仅清本人活动记录并递增历史纪元" },
  { endpoint: "/api/continue", state: "已接入", note: "统一继续观看 / 阅读入口：复用漫画与视频进度表，按最近更新排序" },
  { endpoint: "/api/me/summary", state: "已接入", note: "当前用户收藏、历史与续播计数及历史纪元，供导航与清空联动" },
  { endpoint: "/api/sources", state: "已接入", note: "已启用的在线源列表；与后台启停一致，停用或删除立即失效" },
  { endpoint: "/api/sources/{id}/home|category|search|author|detail", state: "已接入", note: "按源筛选、分类浏览、搜索与详情；下载标记由服务端重新准入，清除脚本自报状态" },
  { endpoint: "/api/sources/{id}/play", state: "已接入", note: "播放会话按登录用户绑定；来源停用后旧会话与媒体中继立即 404，不向浏览器返回上游地址或凭据" },
  { endpoint: "/api/sources/{id}/download", state: "已接入", note: "管理员创建在线下载任务；并发重复返回 409；复用后台串行队列、临时文件清理与重试" },
  { endpoint: "/api/upload/remote/{jobId}", state: "已接入", note: "管理员按任务 ID 读取进度；完成任务的本地链接重新执行严格准入后才返回" },
];

export default function V2DiagnosticsPage() {
  usePageTitle("开发诊断");
  return (
    <div className="v2-container v2-diagnostics" id="v2-diagnostics-page">
      <div className="v2-detail-head">
        <div className="v2-detail-head__top">
          <Link to="/library" className="v2-back-link" id="diagnostics-back-link">
            <ArrowLeft size={16} aria-hidden="true" />
            返回作品库
          </Link>
        </div>
        <div className="v2-detail-head__main">
          <div>
            <p className="v2-eyebrow">DIAGNOSTICS · 开发诊断</p>
            <h1 id="diagnostics-heading">开发诊断与接口覆盖</h1>
            <p className="v2-detail-sub">
              这里集中记录开发阶段的隔离库说明、鉴权约束、接口覆盖与验收要点。
              普通浏览页面只保留面向读者的简短提示。
            </p>
          </div>
        </div>
      </div>

      <section className="v2-detail-section v2-diagnostics-section" aria-labelledby="diagnostics-isolation-title">
        <div className="v2-section-head">
          <h2 id="diagnostics-isolation-title">
            <ShieldCheck size={18} aria-hidden="true" />
            隔离库与准入约束
          </h2>
        </div>
        <ul className="v2-diagnostics-list" id="diagnostics-isolation-list">
          <li>
            <b>M1 隔离库只读接口：</b>V2 页面通过现有 M1 只读接口读取隔离库数据，
            不直接读取生产数据库、备份、媒体文件或旧版源码。
          </li>
          <li>
            <b>图片与收藏：</b>图片接口只接受稳定作品与条目 ID，服务端限定只读媒体根目录并拒绝客户端路径；
            鉴权与可见性检查先于缓存和解码，隐藏项、跨作品错配与坏图统一 404 且不泄露路径。
            图片收藏使用独立可写句柄按用户持久化，不写入展示表，重导后保留。
          </li>
          <li>
            <b>首页与规则推荐：</b>首页通过 <code>/api/v2/home</code> 单次聚合返回，只读取通过严格准入的可见作品；
            推荐规则 <code>visible-fill-desc-v1</code> 按可见条目数、总大小与作品 ID 排序并去重，明确标注为规则生成而非人工编辑。
            响应带 <code>private, no-store</code>，账号切换时丢弃旧响应，不缓存个人收藏或进度。
          </li>
          <li>
            <b>严格准入：</b>只展示敏感度为普通、状态为启用、无受限标记、非 bt 来源、
            编号符合规范且全部关联均可见的记录；生成文件不会进入展示表。
          </li>
          <li>
            <b>漫画章节与进度：</b>仅在存在明确章节目录标记时按章展示，否则单卷自然排序，不按数量编章；
            章节与页面使用稳定 ID，阅读进度按用户持久化在独立表，重新导入展示表后仍保留；
            写入使用 revision 守卫，旧请求或旧标签页不会覆盖新进度。
          </li>
          <li>
            <b>视频播放与续播：</b>播放接口只接受稳定作品 / 条目 ID，每次请求重新检查准入与只读媒体根目录；
            原画与兼容副本均支持 Range / HEAD，兼容副本复用旧播放链路探测与转码能力并写入 V2 独立资产表；
            进度按用户、作品、集数持久化，作品级 revision 单调递增，快速切集时旧进度请求会被拒绝而不会覆盖新进度。
          </li>
          <li>
            <b>统一收藏、历史与续播：</b>作品收藏以哨兵条目复用 M4 收藏表，图片收藏继续使用同表条目；
            历史活动记录单独存储并关联现有漫画 / 视频进度表作为续播事实来源，不重复建表；
            所有列表、计数与筛选都按当前用户并重新校验可见性，隐藏项不计入也不可直接访问。
            清空历史只删除本人活动记录并递增历史纪元，旧纪元进度或活动上报不会复活已清空历史，新纪元记录保留。
          </li>
          <li>
            <b>关联不可见：</b>作品、合集、作者/来源与系列之间的引用只在双方均通过准入时出现，
            隐藏或受限记录不会通过关联关系泄露。
          </li>
          <li>
            <b>在线源与本地关联：</b>在线条目、详情和下载任务的“已存本地”链接只在本地视频可见、文件真实存在且非空、
            路径位于允许根目录内时返回；迁移到 V2 隔离库的文件走稳定作品 / 条目播放解析并检查同一准入规则，
            受限或隐藏映射不会回退到旧链接。在线播放会话绑定登录用户并在来源停用后失效。
          </li>
          <li>
            <b>下载状态机：</b>确认后由后台串行队列执行，支持进度、完成、重复（409）、取消与失败重试；
            取消只表示请求已提交，直到任务进入已取消或完成；旧任务清理不会删除新任务文件，临时文件由启动恢复与失败清理处理。
          </li>
          <li>
            <b>排除项直查：</b>隐藏、受限、编号非法或不存在的资源统一返回 404，
            不区分具体原因，也不暴露内部路径或存储位置。
          </li>
          <li>
            <b>鉴权复用：</b>所有接口沿用现有登录鉴权；未登录返回 401，参数错误返回 400，
            隔离库未配置时返回 503，响应带 Cache-Control: no-store。
          </li>
        </ul>
      </section>

      <section className="v2-detail-section v2-diagnostics-section" aria-labelledby="diagnostics-api-title">
        <div className="v2-section-head">
          <h2 id="diagnostics-api-title">
            <Wrench size={18} aria-hidden="true" />
            接口覆盖
          </h2>
          <span>{API_ROWS.length} 组接口</span>
        </div>
        <div className="v2-diagnostics-table-wrap">
          <table className="v2-diagnostics-table" id="diagnostics-api-table">
            <thead>
              <tr>
                <th scope="col">接口</th>
                <th scope="col">状态</th>
                <th scope="col">用途</th>
              </tr>
            </thead>
            <tbody>
              {API_ROWS.map((row) => (
                <tr key={row.endpoint}>
                  <td><code>{row.endpoint}</code></td>
                  <td>{row.state}</td>
                  <td>{row.note}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      <section className="v2-detail-section v2-diagnostics-section" aria-labelledby="diagnostics-gaps-title">
        <div className="v2-section-head">
          <h2 id="diagnostics-gaps-title">接口缺口</h2>
          <span>{DETAIL_GAPS.length} 项未接入</span>
        </div>
        <p className="v2-section-note">
          以下能力仍未接入或仅部分接入，V2 页面不伪造对应数据，只在需要的位置明确说明。
        </p>
        <dl className="v2-gap-list" id="diagnostics-gap-list">
          {DETAIL_GAPS.map((gap) => (
            <div key={gap.label}>
              <dt>{gap.label}</dt>
              <dd>{gap.note}</dd>
            </div>
          ))}
        </dl>
      </section>

      <section className="v2-detail-section v2-diagnostics-section" aria-labelledby="diagnostics-route-title">
        <div className="v2-section-head">
          <h2 id="diagnostics-route-title">路由与验收说明</h2>
        </div>
        <ul className="v2-diagnostics-list" id="diagnostics-route-list">
          <li>
            <b>作品详情深链：</b>
            <code>/library/works/&lt;id&gt;?tab=overview|all|image|video|audio|document|archive|other|comic|metadata&amp;page=2&amp;sort=name</code>。
            刷新后恢复页签、页码与排序；无效页签回退到概览，越界页码收敛到末页。
          </li>
          <li>
            <b>页签切换：</b>切换内容类型时页码复位到第 1 页，排序保留；
            概览与元数据页签不携带页码。
          </li>
          <li>
            <b>返回保留：</b>从详情返回作品库时保留筛选、排序、布局、滚动位置与焦点；
            从旧版页面进入详情时按浏览历史返回。
          </li>
          <li>
            <b>在线源页：</b>
            <code>/library/online?source=&amp;item=&amp;q=&amp;category=&amp;page=</code>。
            支持按源筛选、关键词搜索、分类、卡片预览、详情播放与分集下载状态机；
            保留旧版 <code>/sources</code> 供高级筛选与作者查询，作品详情的在线来源可跳回当前条目。
          </li>
          <li>
            <b>响应式断点：</b>1100px 收起右侧信息栏，900px 切换为移动布局并启用导航抽屉，
            640px 适配窄屏列表与详情操作区。
          </li>
          <li>
            <b>图片查看器：</b>支持左右键、Home / End、缩略图跳转、移动端左右滑动、相邻预加载与跨页序列；
            快速切换只保留最新图片，关闭后返回原条目焦点与滚动位置。
          </li>
          <li>
            <b>漫画连续阅读：</b>
            <code>/library/works/&lt;id&gt;?read=1&amp;from=start</code> 或
            <code>?read=1&amp;chapter=&lt;chapterId&gt;</code> 打开连续滚动阅读器；
            支持页码跳转、章节胶囊、上下章、章末下一章、读完卡片与从头重读，长篇按窗口加载。
            阅读记录位于 <code>/library/history</code>，作品库顶部提供继续阅读入口。
          </li>
          <li>
            <b>视频播放器：</b>
            <code>/library/works/&lt;id&gt;?play=1&amp;item=&lt;itemId&gt;</code> 打开真实视频播放器；
            支持自动播放受阻降级、播放 / 暂停、Range 拖动、快退 / 快进 10 秒、倍速、定时、选集与逐集续播。
            刷新后按地址中的条目与服务器进度恢复；损坏文件先尝试兼容副本，失败时显示可重试提示。
          </li>
          <li>
            <b>旧视频路由：</b>保留旧版 <code>/video/:id</code> 处理；视频不存在时展示降级提示，
            不伪造视频信息。
          </li>
          <li>
            <b>验收环境：</b>仅使用回环地址上的临时隔离库与中性测试数据，
            不写入生产库、备份、媒体或旧版源码，不部署、不提交、不推送。
          </li>
        </ul>
      </section>
    </div>
  );
}
