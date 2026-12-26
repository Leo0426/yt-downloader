package download

import (
	"errors"
	"strconv"
	"strings"
)

// Options are captured when a task is queued so retries retain its settings.
type Options struct {
	SplitChapters    bool `json:"splitChapters,omitempty"`
	ChapterSubtitles bool `json:"chapterSubtitles,omitempty"`
	ClipRange
	Extras
	OutputFormat   string `json:"format,omitempty"`
	MaxResolution  int    `json:"maxResolution"`
	CompatibleMP4  bool   `json:"compatibleMP4"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
	Retries        int    `json:"retries"`
	RateLimitKiB   int    `json:"rateLimitKiB"`
	// ExportIndex only changes the published filename, never the shared cache.
	ExportIndex int `json:"-"`
	// RecoveryStrategy applies only to the current assisted download attempt.
	RecoveryStrategy string `json:"-"`
}

func DefaultOptions() Options { return Options{TimeoutSeconds: 25, Retries: 3} }

// Format treats jobs and settings saved before format selection as MP4.
func (o Options) Format() string {
	if o.OutputFormat == "" {
		return "mp4"
	}
	return o.OutputFormat
}

func (o Options) SubtitlesOnly() bool { return o.Format() == "srt" }

func (o Options) AudioOnly() bool { return o.Format() == "m4a" || o.Format() == "mp3" }

func (o Options) Validate() error {
	if err := o.ClipRange.Validate(); err != nil {
		return err
	}
	if o.SplitChapters && (o.Active() || o.SubtitlesOnly()) {
		return errors.New("按章拆分仅适用于完整视频或音频")
	}
	if o.ChapterSubtitles && (!o.SplitChapters || o.AudioOnly() || o.SubtitleLanguages == "") {
		return errors.New("按章另存字幕时请先选择视频格式和字幕语言")
	}
	if o.ExportIndex < 0 || o.ExportIndex > MaxPlaylistIndex {
		return errors.New("列表序号无效")
	}
	switch o.RecoveryStrategy {
	case "", "network", "combined", "ipv4":
	default:
		return errors.New("未知的辅助下载策略")
	}
	switch o.Format() {
	case "mp4", "mkv", "m4a", "mp3":
	case "srt":
		if !validLanguage(o.SubtitleLanguages) {
			return errors.New("每个 SRT 任务需指定一种字幕语言")
		}
	default:
		return errors.New("请选择有效的输出格式")
	}
	if !ValidResolution(o.MaxResolution) {
		return errors.New("请选择有效的视频分辨率")
	}
	if o.TimeoutSeconds < 5 || o.TimeoutSeconds > 180 {
		return errors.New("连接超时需在 5 到 180 秒之间")
	}
	if o.Retries < 0 || o.Retries > 10 {
		return errors.New("自动重试次数需在 0 到 10 之间")
	}
	if o.RateLimitKiB < 0 || o.RateLimitKiB > 1048576 {
		return errors.New("限速需在 0 到 1048576 KiB/s 之间")
	}
	return o.Extras.validate()
}

// Outputs keeps one independently retriable file per job. Splitting follows
// validation of the whole language list, including duplicate and count limits.
func (o Options) Outputs(saveSubtitles bool) ([]Options, error) {
	if o.SplitChapters {
		o.ChapterSubtitles = saveSubtitles
		return []Options{o}, o.Validate()
	}
	if !o.SubtitlesOnly() && !saveSubtitles {
		return []Options{o}, o.Validate()
	}
	if o.AudioOnly() && saveSubtitles {
		return nil, errors.New("仅视频任务可同时另存字幕")
	}
	if err := o.Extras.validate(); err != nil {
		return nil, err
	}
	if o.SubtitleLanguages == "" {
		return nil, errors.New("请先选择字幕语言")
	}
	var outputs []Options
	if !o.SubtitlesOnly() {
		if err := o.Validate(); err != nil {
			return nil, err
		}
		outputs = append(outputs, o)
	}
	for _, code := range strings.Split(o.SubtitleLanguages, ",") {
		sub := o
		sub.OutputFormat, sub.CompatibleMP4, sub.MaxResolution = "srt", false, 0
		sub.Extras = Extras{SubtitleLanguages: code, AutoSubtitles: o.AutoSubtitles}
		if err := sub.Validate(); err != nil {
			return nil, err
		}
		outputs = append(outputs, sub)
	}
	return outputs, nil
}

func ValidResolution(size int) bool {
	switch size {
	case 0, 480, 720, 1080, 1440, 2160:
		return true
	}
	return false
}

func (o Options) rendition() string {
	if o.AudioOnly() || o.SubtitlesOnly() {
		return ""
	}
	var parts []string
	if o.MaxResolution != 0 {
		parts = append(parts, strconv.Itoa(o.MaxResolution)+"p")
	}
	if o.Format() == "mp4" && o.CompatibleMP4 {
		parts = append(parts, "H264")
	}
	return strings.Join(parts, " ")
}

// Profile only describes output identity. The existing MP4 cache keys are stable.
func (o Options) Profile() string {
	profile := o.rendition()
	if o.Format() != "mp4" {
		profile = strings.TrimSpace(o.Format() + " " + profile)
	}
	if o.SplitChapters {
		profile += " chapters"
		if o.ChapterSubtitles {
			profile += "+srt"
		}
	}
	if o.Active() {
		profile += " clip=" + o.label()
	}
	if o.AudioLanguage != "" && !o.SubtitlesOnly() {
		profile += " audio=" + strings.ToLower(o.AudioLanguage)
	}
	if o.Metadata && !o.SubtitlesOnly() {
		profile += " tags"
	}
	if o.AudioOnly() {
		if o.AudioBitrate != 0 {
			profile += " " + strconv.Itoa(o.AudioBitrate) + "k"
		}
	} else if o.SubtitleLanguages != "" {
		profile += " subs=" + strings.ToLower(o.SubtitleLanguages)
		if o.AutoSubtitles {
			profile += " auto"
		}
	}
	return strings.TrimSpace(profile)
}

func (j *job) key(m media) string {
	if profile := j.options.Profile(); profile != "" {
		return digest(m.key() + "\x00" + profile)
	}
	return m.key()
}

func (j *job) extension() string {
	if j.options.SplitChapters {
		return ".zip"
	}
	return "." + j.options.Format()
}
func (j *job) objectFilename() string { return "video" + j.extension() }

func (j *job) filename(m media) string {
	var suffix string
	if label := j.options.rendition(); label != "" {
		suffix += " (" + label + ")"
	}
	if j.options.AudioOnly() && j.options.AudioBitrate != 0 {
		suffix += " (" + strconv.Itoa(j.options.AudioBitrate) + "k)"
	}
	if j.options.AudioLanguage != "" && !j.options.SubtitlesOnly() {
		suffix += " (audio " + strings.ToLower(j.options.AudioLanguage) + ")"
	}
	if j.options.SplitChapters {
		suffix += " (chapters " + j.options.Format() + ")"
	}
	if j.options.Active() {
		suffix += " (" + j.options.label() + ")"
	}
	if j.options.SubtitlesOnly() {
		suffix += "." + strings.ToLower(j.options.SubtitleLanguages)
	} else {
		if !j.options.AudioOnly() && j.options.SubtitleLanguages != "" {
			suffix += " (subs)"
		}
		if j.options.Metadata {
			suffix += " (tags)"
		}
	}
	// Leave room for list numbering and a collision suffix without truncating the ID.
	suffix += j.extension()
	m.Title = sanitize(m.Title, min(140, 236-len(suffix)-len(sanitize(m.ID, 64))-4))
	return strings.TrimSuffix(filename(m), ".mp4") + suffix
}
