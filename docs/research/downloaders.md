# YT Downloader 同类产品核心能力调研

2026-12-26 · **优先补齐播放列表选集和按语言保存字幕。** 下表四款下载器都支持下载播放列表和获取字幕，具体选择方式各有差异。项目原有[批量入口][app]能接收多个独立链接，但[一个列表只能得到首项][video]，[成品封装][convert]也[不会保留未映射的字幕轨][map]。

调研对比一次性下载流程，另用 Pinchflat 观察长期归档。证据来自产品官方指南和源码，未对外部产品进行实机测速。仓库基线取改动前的 `e347e701da8804efa3c3f8d8f5da3c7843d3fbeb`。下文文件链接方便查看当前实现，基线行号可用 `git show e347e70:相对路径` 核对。当前用法见 [README](../../README.md)。

## 用户拿到一条链接之后

| 产品 | 如何选择下载范围 | 如何选择成品 |
| --- | --- | --- |
| MeTube（自托管 Web） | [只探测列表或频道，显示标题和时长][m-browse]。[默认不选，确认时只返回勾选且去重的链接][m-confirm]。 | [每次可选画质、格式、目录，支持视频、音频、字幕和封面][m]。 |
| Parabolic（桌面） | [按所选条目创建独立任务，可倒序、加序号或设置起止时间][p-add]。 | [按条目筛选实际存在的字幕语言][p-add]，支持[多种音视频格式、元数据和并发下载][p]。 |
| YoutubeDownloader（桌面） | [接受视频、列表、频道和搜索词][y]。[用户选中条目后才可确认，按所选条目排队][y-confirm]。 | [可选画质和格式，自动嵌入字幕、其他语言音轨及媒体标签][y]。 |
| 4K Video Downloader Plus（桌面） | [粘贴后明确选择下载整个列表，再选格式、画质和目录][k-list]。 | [启用字幕后从可用列表选择一种或多种语言][k-sub]。 |

以上样本反映功能覆盖情况，不能据此估算市场占有率或用户使用频率。这里把四款均覆盖、且会改变实际下载范围或内容的缺口列为第一优先级。

## 与改动前版本的差距

| 优先级 | 基线与用户影响 | 建议及检查方法 |
| --- | --- | --- |
| 已覆盖 | [入队逻辑][app]（235–308 行）支持每批 1–500 个链接，按归属、目录、输出配置和规范化链接对进行中的任务去重。[选项][opts]支持 MP4、MKV、M4A、MP3 和分辨率上限。[设置][settings]和[队列][app]支持并发、暂停、取消、失败重试及重启恢复。 | 新入口复用已有队列。重复提交、跨账户可见性、[中断续传及缓存损坏恢复][engine-tests]都应继续通过。 |
| 优先补齐 · 播放列表 | [NormalizeURL][engine]（87–98 行）会把带 `v` 和 `list` 的 YouTube 观看地址规范为单视频。[args 与 firstEntry][video]（18–106 行）又限制只取首项。要下载多集，用户得准备多个链接。 | 参照 [MeTube][m-browse] 设置单独的列表预览入口。保留原单条行为，选集前保留列表参数，选中后再逐条规范化和去重。检查混合链接、重复项、空列表、超限和取消预览，预览本身不创建任务。 |
| 优先补齐 · 字幕 | [任务选项][opts]（10–20 行）没有字幕偏好。[convert][convert]（12–49 行）只映射首个主视频和首条音轨，单独在下载阶段开启内嵌仍会在[最终封装时丢失字幕][map]。 | 参照 [4K 的语言选择][k-sub] 和 [Parabolic 的逐条匹配][p-add]。视频可选字幕，默认关闭，找不到时明确提示。检查有字幕、无字幕、仅自动字幕和纯音频四种输入。 |
| 可继续增强 · 整理文件 | [MeTube 有列表和频道命名模板][m-name]，[Parabolic 可加序号][p-add]，[YoutubeDownloader 可嵌入标签][y]。项目按[标题、ID][engine]及[配置][opts]命名，任务未单独记录列表序号。 | 可先提供列表序号和标题等有限字段。原有[文件名清洗][engine]、[避免覆盖同名文件][cache]及[路径约束][root]需要保留。 |
| 独立场景 · 自动订阅 | [MeTube][m-sub] 默认只跟进新增条目，[4K 的付费订阅][k-auto]区分是否包含已有内容，[Pinchflat][pinch]以按规则定期检查频道或列表为主。[项目队列循环][app]（494–547 行）只调度已有任务和工具维护。 | 订阅会在初次操作后持续占用网络与磁盘。建议单独设计启停、扫描上限、已见 ID、失败记录和账户权限复核，手动展开列表时避免隐式订阅。[MeTube 的订阅状态和扫描策略][m-sub] |

## 本次实现与验证

- [列表解析](../../internal/download/preview.go)和[预览界面](../../web/preview.js)提供单视频探测、按页选集、搜索和可选编号。直接提交仍取单项。用[本地双视频页面及模拟列表](../../internal/download/preview_test.go)验证解析和过滤，用[导出测试](../../internal/download/rooted_test.go)确认不同编号共享媒体缓存。
- [成品选项](../../internal/download/extras.go)支持按语言嵌入文字字幕、写入标题、作者和章节，并提供纯音频目标码率。[离线媒体测试](../../internal/download/extras_test.go)检查 MP4、MKV 的字幕及四种输出格式的章节，覆盖自动字幕开关。当前不另存字幕文件。
- [队列](../../app.go)和[多选界面](../../web/selection.js)支持单项与批量管理。[队列测试](../../batch_test.go)覆盖越权、落盘失败、重启和预览取消。没有加入持续订阅或任意命名模板。

## 落地时容易遗漏的边界

1. **列表预览只返回需要的字段。** yt-dlp 的 [`--yes-playlist`][yt-list] 可处理同时指向视频与列表的链接，[`--playlist-items`][yt-limit] 可限定范围，[`--flat-playlist`][yt-flat] 配合 [`--dump-single-json`][yt-json] 适合仅探测。扁平条目可能缺少元数据，[不可用视频也可能出现在结果中][yt-notes]。缺标题或时长要有回退，跳过无效链接和已知不可用项，截断时提示用户。建议沿用 [`jobs.create` 权限][http]，限制运行时间和响应体积。[现有进程封装][process]会把标准输出收进内存。
2. **区分源字幕、自动字幕和聊天记录。** [yt-dlp 字幕选项][yt-sub]允许语言表达式，[聊天记录也属于字幕][yt-notes]。建议界面传受限的语言代码。若允许自动字幕兜底，同时启用普通字幕和自动字幕时，[yt-dlp 会优先采用相同语言代码的普通字幕][yt-match]。对多语言请求，按实际得到的轨道反馈结果。
3. **检查最终成品和旧缓存。** [yt-dlp 内嵌字幕支持的容器有范围限制][yt-embed]。若选择内嵌，需在[最终 FFmpeg 转码及回退路径][convert]保留所选字幕轨，并用 [ffprobe][video] 验证。[配置标识][opts]同时影响[入队去重][app]和[缓存复用][cache]，不同字幕选项应隔离，关闭字幕时应能复用旧缓存。若选择独立字幕文件，则要扩展[单文件任务和权限检查][app]及[成品读取限制][root]，确保只能领取当前账户有权访问的任务附件。

[m]: https://github.com/alexta69/metube/blob/954c4a21e74d8691a643498ac7ce4fdfa09a6ce8/README.md#L6-L10
[m-browse]: https://github.com/alexta69/metube/blob/954c4a21e74d8691a643498ac7ce4fdfa09a6ce8/ui/src/app/components/playlist-browser.component.ts#L19-L108
[m-confirm]: https://github.com/alexta69/metube/blob/954c4a21e74d8691a643498ac7ce4fdfa09a6ce8/ui/src/app/components/playlist-browser.component.ts#L133-L176
[m-name]: https://github.com/alexta69/metube/blob/954c4a21e74d8691a643498ac7ce4fdfa09a6ce8/README.md#L81-L88
[m-sub]: https://github.com/alexta69/metube/wiki/Subscriptions
[p]: https://github.com/NickvisionApps/Parabolic/blob/1118e6a3abbf5ffc1f764c4c9781f98d4c0482d4/README.md#L26-L39
[p-add]: https://github.com/NickvisionApps/Parabolic/blob/1118e6a3abbf5ffc1f764c4c9781f98d4c0482d4/Nickvision.Parabolic.Shared/Controllers/AddDownloadDialogController.cs#L69-L127
[y]: https://github.com/Tyrrrz/YoutubeDownloader/blob/559fcce201f3d28987e6fc5b74fc60c97c8a8472/Readme.md#L43-L53
[y-confirm]: https://github.com/Tyrrrz/YoutubeDownloader/blob/559fcce201f3d28987e6fc5b74fc60c97c8a8472/YoutubeDownloader/ViewModels/Dialogs/DownloadMultipleSetupViewModel.cs#L45-L122
[k-list]: https://www.4kdownload.com/howto/howto-download-youtube-playlist/13
[k-sub]: https://www.4kdownload.com/howto/howto-download-youtube-subtitles/3
[k-auto]: https://www.4kdownload.com/howto/howto-auto-download-youtube-playlists/2
[pinch]: https://github.com/kieraneglin/pinchflat#readme
[yt-flat]: https://github.com/yt-dlp/yt-dlp/blob/525b8ebc637f3b8c85172755d6a606bd741b4080/README.md#L402-L406
[yt-limit]: https://github.com/yt-dlp/yt-dlp/blob/525b8ebc637f3b8c85172755d6a606bd741b4080/README.md#L486-L495
[yt-list]: https://github.com/yt-dlp/yt-dlp/blob/525b8ebc637f3b8c85172755d6a606bd741b4080/README.md#L535-L538
[yt-json]: https://github.com/yt-dlp/yt-dlp/blob/525b8ebc637f3b8c85172755d6a606bd741b4080/README.md#L796-L804
[yt-sub]: https://github.com/yt-dlp/yt-dlp/blob/525b8ebc637f3b8c85172755d6a606bd741b4080/README.md#L896-L914
[yt-embed]: https://github.com/yt-dlp/yt-dlp/blob/525b8ebc637f3b8c85172755d6a606bd741b4080/README.md#L1000-L1018
[yt-match]: https://github.com/yt-dlp/yt-dlp/blob/525b8ebc637f3b8c85172755d6a606bd741b4080/yt_dlp/YoutubeDL.py#L3187-L3201
[yt-notes]: https://github.com/yt-dlp/yt-dlp/blob/525b8ebc637f3b8c85172755d6a606bd741b4080/README.md#L2341-L2343
[map]: https://ffmpeg.org/ffmpeg.html#Manual-stream-selection
[app]: ../../app.go
[http]: ../../http.go
[root]: ../../media_root.go
[settings]: ../../settings.go
[opts]: ../../internal/download/options.go
[cache]: ../../internal/download/cache.go
[process]: ../../internal/download/process.go
[engine]: ../../internal/download/engine.go
[engine-tests]: ../../internal/download/engine_test.go
[video]: ../../internal/download/video.go
[convert]: ../../internal/download/convert.go
