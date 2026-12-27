# 映屿

映屿（yingyu-media）是面向个人和家庭的自托管媒体库。将有权使用的本地媒体目录交由管理员试扫并确认入库，登录用户可以浏览视频、相册和漫画，搜索、收藏并续播。原媒体文件保留在原目录。

[![深色首页：视频浏览、筛选与搜索](docs/images/home-dark.webp)](docs/images/home-dark.webp)

截图中的媒体和标题均为专门绘制的虚构演示数据，无人物、无音轨。点击图片可查看原图。

<details>
<summary>查看浅色首页、播放器、搜索、手机及管理后台</summary>

**浅色首页**

[![浅色首页](docs/images/home-light.webp)](docs/images/home-light.webp)

**播放器**

[![播放器、控制条和选集](docs/images/player.webp)](docs/images/player.webp)

**搜索**

[![多个搜索结果](docs/images/search.webp)](docs/images/search.webp)

**手机浏览**

[![手机首页](docs/images/mobile.webp)](docs/images/mobile.webp)

**管理后台**

[![管理概览](docs/images/admin.webp)](docs/images/admin.webp)

</details>

## 功能与范围

本源码提供本地媒体库、目录试扫与确认入库、播放、搜索、收藏、历史、续播和短视频浏览，以及用户、媒体库和备份管理。新建存储支持本地与 WebDAV。不同浏览器支持的格式不同；转封装和转码会消耗服务器资源。

本源码不捆绑站点脚本，不提供专有网盘驱动、云端转存或在线字幕提供方；页面中的通用接口不代表这些服务已经配置。媒体、外部账号、默认更新渠道和可下载发行包不随源码提供。模板中 online_sources 为空，夜间调度及 Telegram 均关闭；旧配置或升级保留的设置可能不同，请检查实际配置。

## 从源码运行

以下步骤针对**全新空目录和空媒体库**。需要 Go 1.27.3、Node.js 24.20.0 或兼容的 24.x、npm 11.19.0 或 12.2.1 系列、FFmpeg 与 ffprobe。依赖按 go.sum 和 package-lock.json 准备；Go 模块与 npm 依赖需要可用源或完整缓存。使用普通用户，在全新的源码根目录构建。首个源码版 v0.1.0 使用版本值 0.1.0，省略前缀 v 和构建元数据。

~~~bash
set -e
version=0.1.0
npm ci --ignore-scripts --no-audit --no-fund
YINGYU_VERSION="$version" npm run build
test "$(node -p 'require("./dist/frontend.json").version')" = "$version"
(cd backend && CGO_ENABLED=0 go build -mod=readonly -buildvcs=false -trimpath -o ../server ./cmd/server)
(cd backend && CGO_ENABLED=0 go build -mod=readonly -buildvcs=false -trimpath -o ../v2import ./cmd/v2import)
~~~

首次安装时创建独立数据目录；如果 data 或 config.yaml 已存在，先停止并确认数据来源。**清单导入会替换清单数据，不能用于已有库。**

~~~bash
set -e
umask 077
mkdir data
mkdir -p media/inbox
cp backend/config.example.yaml config.yaml
printf '%s\n' '{"resources":[],"subjects":[],"series":[],"files":[]}' > empty.json
./v2import --mode import --manifest empty.json --db "$PWD/data/library.db"
./v2import --mode verify --db "$PWD/data/library.db"
~~~

verify 应显示 schema_version 为 10 和零个可见视频。编辑 config.yaml 中已有的 v2 分组，保留其余设置，并将 media_root 指向服务可读取的媒体根；示例使用上述独立目录。相对路径从启动目录解析。

~~~yaml
v2:
  database_path: ./data/library.db
  media_root: ./media
  ingest_root: inbox
  isolated_preview: false
~~~

实际文件中请修改现有 v2 分组的对应字段，保留其余字段，不要新增重复的 v2 键。将有权使用的媒体放入或以只读方式挂载到获准子目录。确认 FFmpeg 和 ffprobe 可被服务进程找到，然后从源码根目录读取前端清单中的版本并传给服务。

~~~bash
set -e
version=$(node -p 'require("./dist/frontend.json").version')
VIDEO_IMAGE_VERSION="$version" VIDEO_FRONTEND_DIR="$PWD/dist" ./server
~~~

在本机打开 <http://127.0.0.1:9191/login>，首次初始化管理员。进入「后台 → 媒体库管理 → 目录入库」，打开获准目录，试扫后核对内容和目录标签，勾选授权再确认入库。首次使用少量文件并用普通账号检查展示与播放。文件名、标题和封面可能包含敏感信息；挂载权限与目录名公开是不同的决定。

## 备份、升级与迁移

日常在「后台 → 备份恢复」同时选择用户信息和新版媒体库数据库记录，校验并将备份移到实例之外。备份不含媒体原文件；另行备份媒体、配置、挂载关系和配套前后端。备份可能包含私人信息，应限制访问。

升级前暂停写入并停服，连同主库、V2 库、SQLite 旁文件、配置及程序版本做同一时点的完整快照。先在隔离副本验证新版本和恢复，再切换；回滚时恢复匹配旧程序的完整快照，升级后写入的数据可能丢失。V2 schema 8 或 9 的迁移应先备份，在副本用配套 v2import 的 migrate 和 verify 模式（数据库参数使用绝对路径）验证。旧主库不会自动转换成 V2 库，不能仅靠更改路径完成迁移；账号、收藏、历史与媒体映射须逐项核对。

恢复只使用可信备份，在隔离副本检查身份、内容与播放。恢复请求受理不代表恢复已经完成：直接运行的非托管服务可能退出以等待重启；日志确认等待恢复且退出码为 75 时，若未自动拉起，用原配套程序、前端路径和实例配置重启。其他退出码或异常先检查日志和备份状态，不要盲目重复恢复。启动后检查恢复结果，重新登录并再次备份核验。删除有个人记录的账号或同名重建后恢复，可能导致后续联合备份失败；保留独立停机快照并核对恢复结果。

媒体原文件须另行备份。复制媒体或变更挂载后，如列表仍有记录但文件无法读取，先核对媒体文件和挂载指向是否正确，再对获准目录试扫、审核变更并确认入库，检查公开目录标签；不要对未经确认的目录盲目试扫。对外访问前完成管理员初始化、HTTPS 与访问控制。

### 使用新版本升级

每次前端内容变化都要使用新的版本号。比如下一版若为 v0.1.1，在新源码目录将构建命令中的 `version=0.1.0` 改为 `version=0.1.1` 并完整构建。保留旧版程序和配套 dist。按备份与迁移说明停服、做完整快照并在副本验证后，将环境变量 `INSTANCE_DIR` 设为原实例工作目录的绝对路径，在新源码根目录执行以下命令。

~~~bash
set -e
release_dir="$PWD"
version=$(node -p 'require("./dist/frontend.json").version')
cd "${INSTANCE_DIR:?请先设置原实例工作目录}"
test -f config.yaml
test -d data
VIDEO_IMAGE_VERSION="$version" VIDEO_FRONTEND_DIR="$release_dir/dist" "$release_dir/server"
~~~

沿用原配置、数据库和媒体路径，已有库禁止再次导入空清单。启动后核对 `GET /api/server` 的 `version` 与 `dist/frontend.json` 一致，`apiVersion` 表示接口兼容版本。同名同版本的前端已有不同内容时，服务会拒绝启动。请恢复原配套构建，或使用新的版本号重新构建，保留已有的前端版本目录和清单。

## 来源与许可

映屿基于 [nianzhibai/91](https://github.com/nianzhibai/91) 与 [nianzhibai/91-web](https://github.com/nianzhibai/91-web) 两个 MIT 许可的上游项目独立二次开发，与上游没有官方隶属或背书关系。二次开发包括新版媒体库、目录授权入库、播放记录与推荐偏好、管理与备份流程以及桌面和移动界面。上游原始版权为 Copyright (c) 2026 nianzhibai，项目沿用 [MIT 许可](LICENSE)；再分发请保留完整版权与许可声明。第三方组件及相关声明见 [NOTICE.md](NOTICE.md)、[THIRD_PARTY.tsv](THIRD_PARTY.tsv) 和 [DEPENDENCY_EVIDENCE.md](DEPENDENCY_EVIDENCE.md)。请确保对使用、展示和分享的媒体拥有相应权利。
