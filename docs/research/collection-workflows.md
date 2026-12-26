# 选集之后，怎样拿到想要的片段、字幕和整批文件

2026-12-26 · **建议先做单个时间段或章节剪辑、独立 SRT，再让 Web 用户一次取回多份成品。** 前两项在多款工具中都有明确入口。ZIP 的直接样本较少，但能解决本站[批量操作][jobs]之后仍要[逐个取回文件][file]的问题。音轨语言和持续订阅分别排在后面。

本轮承接[上一轮调研](downloaders.md)。基线为 `dfc0696`，已有[选集预览][preview]、[嵌入文字字幕和写入章节][extras]、[批量队列管理][app]。以下记录基线差距和建议验收条件，当前实现以 [README](../../README.md) 为准。仓库链接指向当前文件，原逻辑可用 `git show dfc0696:相对路径` 复核。外部证据来自官方指南、发行记录和固定提交的源码，未进行实际媒体下载或速度测试。排序综合考虑多款产品是否支持、与现有操作的衔接以及改动范围，不能据此推断市场份额或需求频率。

## 功能相似，操作边界有何不同

| 顺序 | 一手资料中的实际操作 | 对本站的意义 |
| --- | --- | --- |
| 1 · 剪辑 | [MeTube][m-clip] 只给视频和音频提交起止时间，按章节拆分另设开关和编号模板。[Parabolic][p-item] 按列表条目读取时间，[检查先后顺序与总时长][p-time]。[Youwee][w-clip] 在任务旁提供剪刀按钮和时间输入格式化。[yt-dlp-gui][g-chapter] 还可选择指定章节。 | [预览][preview]能看到时长，[元数据][extras]能写入章节。建议先让用户点一章填入起止时间，可以修改并导出一个片段。整片拆成多份会影响[每项一个成品路径的任务结构][app]。 |
| 2 · 独立字幕 | [yt-dlp-gui][g-sub] 区分内嵌、独立文件和烧录。[Pinchflat][k-sub] 将保存 SRT、自动字幕和内嵌映射为不同选项。[Youwee][w-sub] 处理了内嵌后是否保留独立字幕、删除媒体时如何处理字幕的问题。 | [下载阶段][fetch]已生成临时 SRT，[封装][extras]后[清理工作目录][stage]。可以先从成品导出某条文字轨，再按需求支持同时保存独立文件。 |
| 3 · 批量取回 | [REEL][z-zip] 先列出播放列表，再下载全部并保存 ZIP。该样本展示的是单个列表的流程。 | 本站[队列可多选][jobs]，但[浏览器取回链接][file]对应单个任务。建议扩展成从多个已完成任务按需打包，允许跨列表。这是本站的设计选择。 |
| 4 · 音轨语言 | [4K Video Downloader Plus][4k-audio] 手动模式在解析后选择一条或多条配音，智能模式预设偏好，找不到时用默认音轨。[YoutubeDownloader][y-audio] 可自动内嵌其他语言音轨。 | [现有封装][convert]只映射第一条音轨。建议先支持一种首选语言，并显示是否回退。多音轨保留可另行评估。 |
| 5 · 增量归档 | [MeTube][m-subscribe] 初次将历史条目标记为已见。默认每轮看最新 50 条，跳过私密和已删除的占位条目，预告直播等到开播才入队。[4K 的付费订阅][4k-subscribe] 可只取后续新增，或同时补齐历史条目。 | [现有调度循环][app]负责已有任务和工具维护。持续订阅需保存独立状态，建议保持[手动预览][preview]的一次性行为，订阅另设明确入口。 |

## 实施和验收建议

### 剪辑后要检查画面、音频、字幕和章节

- [yt-dlp 的范围下载][d-section]支持时间段或章节匹配，[拆分章节][d-split]会输出多个文件。若首版采用完整下载后本地剪辑，界面应说明仍会下载原文件。对已知时长要求 `0 ≤ 开始 < 结束 ≤ 总时长`。预览缺时长时在解析后再次检查，避免无效区间变成整片下载。[Parabolic 的时间解析][p-time]
- 同一链接的整片、不同区间应有不同的[配置与缓存标识][opts]，等价时间写法应能[去重][app]。保留[原始下载完整性检查][fetch]，在[最终检查][convert]按片段长度验证成品。加入非关键帧起点和纯音频用例。[FFmpeg 的输入定位说明][ff-time]指出直接复制流可能保留目标起点之前的内容。
- 用从第 10 秒到第 25 秒的片段做离线测试。第 8–12 秒的字幕应变为第 0–2 秒，第 23–30 秒应变为第 13–15 秒，区间外条目应消失。章节也只保留交集并重设时间原点。[FFmpeg 默认会复制章节][ff-chap]，需明确选择裁好的章节或禁用复制。[to-be-downloaded 的取舍][t-clip]是剪辑时不给片段附加整片字幕。若无法保证同步，应在提交前明确提示限制。

### 独立字幕有两种交付方式

- **从成品导出**时，按[成品实际包含的字幕轨][extras]列出语言，通过 [FFmpeg 指定轨道][ff-map]转为 SRT。明确标注来自成品。MP4 中的文字轨已转为 `mov_text`，无需承诺逐字节保留源字幕。[当前字幕编码][extras]
- **随媒体另存**时，复用 [yt-dlp 的语言选择][d-sub]和 [SRT 转换][d-srt]，在[清理临时文件][stage]前登记每个实际生成的文件。用多语言、缺失语言、重启、删除、缓存命中但附件丢失等用例验证。只允许按授权任务及服务端登记的附件标识取回，保留[目录和常规文件检查][root]。

### 批量取回应与队列控制分开

[现有多选][jobs]按 `jobs.control` 过滤，[取回接口][http]要求 `jobs.files`，还要检查[每个任务的可见性][app]。建议用仅有查看和文件权限的账户测试成功取回，再用包含他人不可见任务、缺失文件、符号链接的混合请求测试拒绝。写出首字节前逐项核实[已完成或命中缓存的成品][root]，避免产生看似成功的残缺包。[Go 的 ZIP 写入器][go-zip]要求相对路径，同名条目会并存。建议仅保留安全文件名，按选择顺序解决重名，传输中断及时关闭文件。

### 音轨偏好和订阅各自需要显式规则

- 音轨语言应同时影响[源格式选择][fetch]、[最终轨道映射][convert]和[缓存标识][opts]。测试选中第二条、请求语言缺失、无语言标签及纯音频输出。参照 [4K 的两种模式][4k-audio]，区分用户明确指定的语言和允许回退的偏好。
- 订阅建议按账户保存来源、首次范围、选项快照、已见 ID、检查时间及错误。支持停用和手动检查，入队前复核权限。测试重启去重、私密转公开和短时间新增超过扫描窗口的情形。[MeTube 对扫描上限和可见性的说明][m-subscribe]提示固定扫描窗口可能漏项，需提供补扫或明确显示范围。

## 本轮实现与可复核边界

| 工作流 | 实现与验证 |
| --- | --- |
| 截取与分章 | [单段时间轴](../../internal/download/clip.go)使用整数毫秒，终点超过实测时长时截到结尾。用 [四种格式的非关键帧测试](../../internal/download/clip_test.go)核对时长、字幕和章节。针对整片拆分，[章节导出器](../../internal/download/chapters.go)复用一份源媒体，把逐章校验过的成品打入 ZIP，仍然对应一个队列任务。[三章样片测试](../../internal/download/chapters_test.go)覆盖跨章字幕和没有对白的章节。 |
| 字幕 | [仅取字幕][fetch]、[视频与独立字幕一同入队][app]均已实现。已完成视频旁可再次另存文字字幕，优先复用[嵌入时保留的 SRT 缓存](../../internal/download/cache.go)，缓存缺失时重新向来源申请字幕。该入口没有直接读取任意本地成品的功能。[离线恢复验证](../../internal/download/extras_test.go) |
| Web 批量取回 | [服务端](../../archive.go)先按账户和文件权限检查选择，再发放两分钟有效的一次性取回凭据。取回时再次检查并按顺序传输，不在服务器额外生成整包。[权限、重名、文件变更和过期测试](../../archive_test.go) |
| 音轨选择 | 利用 [yt-dlp 的语言过滤](https://github.com/yt-dlp/yt-dlp#filtering-formats)和 [FFmpeg 的音轨映射][ff-map]，按[语言标签](../../internal/download/audio.go)选择一条音轨。未指定时保留原默认行为，明确指定后无匹配会报错。[测试](../../internal/download/audio_test.go)使用两条采样率不同的静音轨，检查最终保留的是所选轨道。 |
| 列表新增 | [个人收藏](../../collections.go)按手动标记或加入队列记录最近 5000 项，检查时按页比较。适用于手动跟进，未启用后台定时下载。未标记的历史页、被淘汰的条目及更换链接的内容都可能显示为新增。[账户隔离、重启和回滚测试](../../collections_test.go) |

[操作入口与运行命令](../../README.md)及[浏览器测试](../../scripts/e2e/workflows.test.cjs)可在本机复现。测试素材由 FFmpeg 和本机 HTTP 服务生成。本次公开 YouTube 单视频与频道检查均在 TLS 握手阶段中断，尚未验证这两个外部入口的实时可用性。

[m-clip]: https://github.com/alexta69/metube/blob/954c4a21e74d8691a643498ac7ce4fdfa09a6ce8/ui/src/app/services/download-form.service.ts#L414-L448
[p-item]: https://github.com/NickvisionApps/Parabolic/blob/1118e6a3abbf5ffc1f764c4c9781f98d4c0482d4/Nickvision.Parabolic.Shared/Controllers/AddDownloadDialogController.cs#L89-L127
[p-time]: https://github.com/NickvisionApps/Parabolic/blob/1118e6a3abbf5ffc1f764c4c9781f98d4c0482d4/Nickvision.Parabolic.Shared/Models/TimeFrame.cs#L32-L69
[g-chapter]: https://github.com/KingYes/yt-dlp-gui/blob/bcb5e8d194eb3744f80a80ddbbcf9b4ff1aeceff/README.md#L31-L44
[g-sub]: https://github.com/KingYes/yt-dlp-gui/blob/bcb5e8d194eb3744f80a80ddbbcf9b4ff1aeceff/README.md#L24-L29
[w-clip]: https://github.com/vanloctech/youwee/blob/4592e1e91d4274a87102d5a6e187f0e81839f664/CHANGELOG.md#L416-L421
[w-sub]: https://github.com/vanloctech/youwee/blob/4592e1e91d4274a87102d5a6e187f0e81839f664/CHANGELOG.md#L27-L29
[k-sub]: https://github.com/kieraneglin/pinchflat/blob/67d8bd5598f4461c5435bcc66fc8d02b00c607cb/lib/pinchflat/downloading/download_option_builder.ex#L82-L108
[t-clip]: https://github.com/eliorpom-cmd/to-be-downloaded/blob/d121db6807f2b0f78a4e66c91afd877275a76af5/CHANGELOG.md#L106-L113
[z-zip]: https://github.com/Nazky/REEL/blob/7374a32a1bffeedf1ec63f83ed68c41ba9476679/README.md#L68
[y-audio]: https://github.com/Tyrrrz/YoutubeDownloader/blob/559fcce201f3d28987e6fc5b74fc60c97c8a8472/Readme.md#L43-L53
[4k-audio]: https://www.4kdownload.com/howto/faq-howto-select-the-right-audio-dubbing-language
[4k-subscribe]: https://www.4kdownload.com/howto/howto-auto-download-youtube-playlists/2
[m-subscribe]: https://github.com/alexta69/metube/wiki/Subscriptions
[d-section]: https://github.com/yt-dlp/yt-dlp/blob/525b8ebc637f3b8c85172755d6a606bd741b4080/README.md#L620-L629
[d-split]: https://github.com/yt-dlp/yt-dlp/blob/525b8ebc637f3b8c85172755d6a606bd741b4080/README.md#L1076-L1093
[d-sub]: https://github.com/yt-dlp/yt-dlp/blob/525b8ebc637f3b8c85172755d6a606bd741b4080/README.md#L896-L914
[d-srt]: https://github.com/yt-dlp/yt-dlp/blob/525b8ebc637f3b8c85172755d6a606bd741b4080/README.md#L1065-L1069
[ff-time]: https://ffmpeg.org/ffmpeg.html#Main-options
[ff-chap]: https://ffmpeg.org/ffmpeg.html#Advanced-options
[ff-map]: https://ffmpeg.org/ffmpeg.html#Manual-stream-selection
[go-zip]: https://pkg.go.dev/archive/zip#Writer.Create
[preview]: ../../internal/download/preview.go
[app]: ../../app.go
[opts]: ../../internal/download/options.go
[extras]: ../../internal/download/extras.go
[fetch]: ../../internal/download/video.go
[convert]: ../../internal/download/convert.go
[stage]: ../../internal/download/engine.go
[jobs]: ../../web/selection.js
[file]: ../../web/app.js
[http]: ../../http.go
[root]: ../../media_root.go
