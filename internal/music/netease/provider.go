package netease

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/heihei783/saku_music/internal/music"
)

// ProviderID is the stable identifier used in routes and sessions.
const ProviderID = "netease"

// upstreamVersion is the api-enhanced release this adapter is written against.
// The route table in catalog.go is generated from the same tag.
const upstreamVersion = "4.41.1"

var routePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~/-]*$`)

// Provider adapts NeteaseCloudMusicApiEnhanced into the music.Provider contract.
type Provider struct {
	client *Client
	log    *slog.Logger
}

var (
	_ music.Provider              = (*Provider)(nil)
	_ music.PasswordAuthenticator = (*Provider)(nil)
	_ music.RouteLister           = (*Provider)(nil)
)

// New builds the NetEase provider against an api-enhanced base URL.
func New(baseURL string, timeout time.Duration, realIP string, log *slog.Logger) (*Provider, error) {
	client, err := NewClient(baseURL, timeout, realIP)
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	return &Provider{client: client, log: log.With("provider", ProviderID)}, nil
}

// Info implements music.Provider.
func (p *Provider) Info() music.Info {
	return music.Info{
		ID:       ProviderID,
		Name:     "网易云音乐",
		Homepage: "https://music.163.com",
		Upstream: fmt.Sprintf("NeteaseCloudMusicApiEnhanced/api-enhanced %s (%s)", upstreamVersion, p.client.BaseURL()),
		Capabilities: []string{
			"qr_login",
			"password_login",
			"search",
			"raw",
		},
	}
}

// Routes implements music.RouteLister (459 upstream routes at 4.41.1).
func (p *Provider) Routes() []string { return Routes() }

// Health probes the upstream service. api-enhanced serves public/ at "/", so a
// static 200 is much cheaper than any NetEase call.
func (p *Provider) Health(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	reply, err := p.client.Call(ctx, "", http.MethodGet, "/", nil, nil, "")
	if err != nil {
		return err
	}
	if reply.Status >= 500 {
		return music.NewError(http.StatusBadGateway, music.CodeUpstreamError,
			"上游返回 %d", reply.Status)
	}
	return nil
}

/* ------------------------------------------------------------------ login */

// riskData mirrors 网易云风控返回的 data 段（通常带一个验证页地址）。
type riskData struct {
	URL        string `json:"url"`
	VerifyURL  string `json:"verifyUrl"`
	VerifyType int    `json:"verifyType"`
	BlockText  string `json:"blockText"`
}

// Link 返回可用于完成人机验证的地址。
func (r *riskData) Link() string {
	if r == nil {
		return ""
	}
	if r.VerifyURL != "" {
		return r.VerifyURL
	}
	return r.URL
}

type qrKeyResp struct {
	Code int `json:"code"`
	Data struct {
		Code    int       `json:"code"`
		Unikey  string    `json:"unikey"`
		Message string    `json:"message"`
		Msg     string    `json:"msg"`
		Data    *riskData `json:"data"`
	} `json:"data"`
}

type qrCreateResp struct {
	Code int `json:"code"`
	Data struct {
		QRURL string `json:"qrurl"`
		QRImg string `json:"qrimg"`
		Code  int    `json:"code"`
	} `json:"data"`
}

type qrCheckResp struct {
	Code     int    `json:"code"`
	Message  string `json:"message"`
	Msg      string `json:"msg"`
	Nickname string `json:"nickname"`
	Cookie   string `json:"cookie"`
}

// BeginQRLogin returns a fresh QR challenge.
func (p *Provider) BeginQRLogin(ctx context.Context, cookie string) (*music.QRLogin, error) {
	reply, err := p.client.Call(ctx, cookie, http.MethodGet, "/login/qr/key", url.Values{"type": {"3"}}, nil, "")
	if err != nil {
		return nil, err
	}
	var key qrKeyResp
	if err := decode(reply, &key); err != nil {
		return nil, err
	}
	unikey := key.Data.Unikey
	if unikey == "" {
		if key.Data.Code < 0 {
			msg := key.Data.Message
			if msg == "" {
				msg = key.Data.Msg
			}
			return nil, riskError(key.Data.Code, msg, key.Data.Data)
		}
		return nil, upstreamError(reply, "生成二维码 key 失败")
	}

	query := url.Values{"key": {unikey}, "qrimg": {"true"}, "platform": {"pc"}}
	createReply, err := p.client.Call(ctx, cookie, http.MethodGet, "/login/qr/create", query, nil, "")
	if err != nil {
		return nil, err
	}
	var created qrCreateResp
	if err := decode(createReply, &created); err != nil {
		return nil, err
	}
	if created.Data.QRURL == "" {
		return nil, upstreamError(createReply, "生成二维码失败")
	}
	return &music.QRLogin{
		Provider:  ProviderID,
		Key:       unikey,
		QRURL:     created.Data.QRURL,
		QRImage:   created.Data.QRImg,
		ExpiresIn: 300,
	}, nil
}

// PollQRLogin polls `/login/qr/check` and reports 800/801/802/803 as a
// normalised status. On success the rotated cookie is returned for storage.
func (p *Provider) PollQRLogin(ctx context.Context, cookie string, key string) (*music.LoginResult, error) {
	if strings.TrimSpace(key) == "" {
		return nil, music.ErrBadRequest("缺少二维码 key")
	}
	reply, err := p.client.Call(ctx, cookie, http.MethodGet, "/login/qr/check", url.Values{"key": {key}}, nil, "")
	if err != nil {
		return nil, err
	}
	var body qrCheckResp
	if len(reply.Body) > 0 {
		if err := json.Unmarshal(reply.Body, &body); err != nil {
			return nil, music.WrapError(http.StatusBadGateway, music.CodeUpstreamError, err,
				"解析二维码状态失败: %s", truncate(string(reply.Body), 200))
		}
	}

	result := &music.LoginResult{Provider: ProviderID, Code: body.Code, Message: body.Message}
	if result.Message == "" {
		result.Message = body.Msg
	}
	switch body.Code {
	case 800:
		result.Status = music.LoginExpired
	case 801:
		result.Status = music.LoginWaiting
	case 802:
		result.Status = music.LoginScanned
	case 803:
		result.Status = music.LoginSuccess
		merged := reply.Cookie
		if body.Cookie != "" {
			merged = MergeCookieStrings(merged, body.Cookie)
		}
		result.Cookie = merged
		if acc, accErr := p.Account(ctx, merged); accErr == nil {
			result.Account = acc
		} else {
			p.log.Warn("qr login succeeded but account probe failed", "err", accErr)
		}
	default:
		result.Status = music.LoginUnknown
		if result.Message == "" {
			// 风控时上游模块会抛异常，网关只会看到一个 404 JSON。
			result.Message = fmt.Sprintf("上游未返回二维码状态（HTTP %d），可能触发风控，请稍后重试或换网络", reply.Status)
		}
	}
	return result, nil
}

type loginStatusResp struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data *struct {
		Code    int             `json:"code"`
		Account json.RawMessage `json:"account"`
		Profile *accountProfile `json:"profile"`
	} `json:"data"`
}

type accountProfile struct {
	UserID    int64  `json:"userId"`
	Nickname  string `json:"nickname"`
	AvatarURL string `json:"avatarUrl"`
	Signature string `json:"signature"`
	VipType   int    `json:"vipType"`
}

// Account returns the signed-in profile.
func (p *Provider) Account(ctx context.Context, cookie string) (*music.Account, error) {
	reply, err := p.client.Call(ctx, cookie, http.MethodGet, "/login/status", nil, nil, "")
	if err != nil {
		return nil, err
	}
	var body loginStatusResp
	if err := decode(reply, &body); err != nil {
		return nil, err
	}
	if body.Data == nil || body.Data.Profile == nil || body.Data.Profile.UserID == 0 {
		msg := body.Msg
		if body.Data != nil && body.Data.Code != 0 && body.Data.Code != 200 {
			msg = fmt.Sprintf("上游返回 code=%d", body.Data.Code)
		}
		if msg == "" {
			msg = "未登录"
		}
		return nil, music.ErrUnauthorized("%s", msg).WithProvider(ProviderID)
	}
	profile := body.Data.Profile
	return &music.Account{
		Provider:  ProviderID,
		UserID:    strconv.FormatInt(profile.UserID, 10),
		Nickname:  profile.Nickname,
		AvatarURL: profile.AvatarURL,
		Signature: profile.Signature,
		VIPType:   profile.VipType,
		VIPLabel:  vipLabel(profile.VipType),
	}, nil
}

func vipLabel(vipType int) string {
	switch vipType {
	case 0:
		return ""
	case 10:
		return "音乐包"
	case 11:
		return "黑胶VIP"
	case 100, 111:
		return "黑胶SVIP"
	default:
		return "VIP"
	}
}

// LoginByPassword implements music.PasswordAuthenticator (手机号 / 邮箱).
func (p *Provider) LoginByPassword(ctx context.Context, cookie string, cred music.Credential) (*music.LoginResult, error) {
	var route string
	query := url.Values{}

	password := cred.Password
	if cred.MD5Password != "" {
		query.Set("md5_password", cred.MD5Password)
	} else if password != "" {
		query.Set("password", password)
	} else {
		return nil, music.ErrBadRequest("缺少密码")
	}

	switch {
	case cred.Phone != "":
		route = "/login/cellphone"
		query.Set("phone", cred.Phone)
		if cred.CountryCode != "" {
			query.Set("countrycode", cred.CountryCode)
		}
	case cred.Email != "":
		route = "/login/email"
		query.Set("email", cred.Email)
	default:
		return nil, music.ErrBadRequest("需要手机号或邮箱")
	}

	reply, err := p.client.Call(ctx, cookie, http.MethodPost, route, query, nil, "")
	if err != nil {
		return nil, err
	}
	var body struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Msg     string `json:"msg"`
		Account *struct {
			ID       int64  `json:"id"`
			UserName string `json:"userName"`
		} `json:"account"`
		Profile *accountProfile `json:"profile"`
	}
	if err := json.Unmarshal(reply.Body, &body); err != nil {
		return nil, music.WrapError(http.StatusBadGateway, music.CodeUpstreamError, err,
			"解析登录响应失败: %s", truncate(string(reply.Body), 200))
	}
	if body.Code != 200 {
		msg := body.Message
		if msg == "" {
			msg = body.Msg
		}
		if msg == "" {
			msg = fmt.Sprintf("登录失败（上游 code=%d）", body.Code)
		}
		return &music.LoginResult{Provider: ProviderID, Status: music.LoginRefused, Code: body.Code, Message: msg},
			music.NewError(http.StatusUnauthorized, music.CodeUnauthorized, "%s", msg).WithProvider(ProviderID)
	}

	result := &music.LoginResult{Provider: ProviderID, Status: music.LoginSuccess, Code: body.Code, Cookie: reply.Cookie}
	if acc, accErr := p.Account(ctx, reply.Cookie); accErr == nil {
		result.Account = acc
	} else if body.Profile != nil {
		// Fall back to the embedded profile when /login/status lags behind.
		result.Account = &music.Account{
			Provider:  ProviderID,
			UserID:    strconv.FormatInt(body.Profile.UserID, 10),
			Nickname:  body.Profile.Nickname,
			AvatarURL: body.Profile.AvatarURL,
			VIPType:   body.Profile.VipType,
			VIPLabel:  vipLabel(body.Profile.VipType),
		}
	}
	return result, nil
}

/* ----------------------------------------------------------------- search */

var searchTypeByKind = map[string]string{
	music.KindSong:     "1",
	music.KindAlbum:    "10",
	music.KindArtist:   "100",
	music.KindPlaylist: "1000",
	music.KindMV:       "1004",
	music.KindLyric:    "1006",
	music.KindUser:     "1002",
	music.KindRadio:    "1009",
	music.KindVideo:    "1014",
}

type searchResp struct {
	Code    int       `json:"code"`
	Msg     string    `json:"msg"`
	Message string    `json:"message"`
	Data    *riskData `json:"data"`
	Result  *struct {
		Songs     []songHit `json:"songs"`
		SongCount int       `json:"songCount"`
		HasMore   bool      `json:"hasMore"`

		Albums     []albumHit `json:"albums"`
		AlbumCount int        `json:"albumCount"`

		Artists     []artistHit `json:"artists"`
		ArtistCount int         `json:"artistCount"`

		Playlists     []playlistHit `json:"playlists"`
		PlaylistCount int           `json:"playlistCount"`
	} `json:"result"`
}

type hitArtist struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type songHit struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// cloudsearch shape (rich, preferred): ar / al / dt / alia / mv
	Ar []hitArtist `json:"ar"`
	Al struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"al"`
	DT   int64    `json:"dt"`
	MV   int64    `json:"mv"`
	Alia []string `json:"alia"`

	// legacy /search shape: artists / album / duration / mvid / alias
	Artists []hitArtist `json:"artists"`
	Album   struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"album"`
	Duration int64    `json:"duration"`
	MVID     int64    `json:"mvid"`
	Alias    []string `json:"alias"`

	Fee int `json:"fee"`
}
type albumHit struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	PicURL    string `json:"picUrl"`
	Size      int    `json:"size"`
	PublishMS int64  `json:"publishTime"`
	Artists   []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"artists"`
}

type artistHit struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	PicURL    string   `json:"picUrl"`
	Alias     []string `json:"alias"`
	AlbumSize int      `json:"albumSize"`
}

type playlistHit struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	CoverImgURL string `json:"coverImgUrl"`
	TrackCount  int    `json:"trackCount"`
	Description string `json:"description"`
	Creator     struct {
		Nickname string `json:"nickname"`
	} `json:"creator"`
}

// Search implements music.Provider for song/album/artist/playlist.
func (p *Provider) Search(ctx context.Context, cookie string, req music.SearchRequest) (*music.SearchResult, error) {
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return nil, music.ErrBadRequest("缺少搜索关键词")
	}
	kind := req.Kind
	if kind == "" {
		kind = music.KindSong
	}
	typeCode, ok := searchTypeByKind[kind]
	if !ok {
		return nil, music.ErrBadRequest("不支持的搜索类型 %q", kind).WithProvider(ProviderID)
	}
	if kind != music.KindSong && kind != music.KindAlbum && kind != music.KindArtist && kind != music.KindPlaylist {
		return nil, music.ErrNotSupported(
			"归一化搜索暂不支持 %s，请改用原始路由 /api/%s/search?type=%s", kind, ProviderID, typeCode).WithProvider(ProviderID)
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}

	params := url.Values{
		"keywords": {query},
		"type":     {typeCode},
		"limit":    {strconv.Itoa(limit)},
		"offset":   {strconv.Itoa(offset)},
	}
	// cloudsearch 返回字段最全（al.picUrl / dt / ar / alia），旧版 /search 作为兜底。
	reply, err := p.client.Call(ctx, cookie, http.MethodGet, "/cloudsearch", params, nil, "")
	if err != nil {
		return nil, err
	}
	var body searchResp
	if err := decode(reply, &body); err != nil {
		return nil, err
	}
	if body.Result == nil && body.Code < 0 {
		// 风控（-460 请求太频繁 / -462 需要验证）没有兜底价值，直接报给客户端。
		return nil, riskError(body.Code, firstNonEmpty(body.Message, body.Msg), body.Data)
	}
	if body.Result == nil {
		reply, err = p.client.Call(ctx, cookie, http.MethodGet, "/search", params, nil, "")
		if err != nil {
			return nil, err
		}
		body = searchResp{}
		if err := decode(reply, &body); err != nil {
			return nil, err
		}
	}
	if body.Result == nil {
		if body.Code < 0 {
			return nil, riskError(body.Code, firstNonEmpty(body.Message, body.Msg), body.Data)
		}
		msg := firstNonEmpty(body.Message, body.Msg, "上游未返回搜索结果")
		return nil, music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "%s", msg).WithProvider(ProviderID)
	}

	out := &music.SearchResult{
		Provider:  ProviderID,
		Query:     query,
		Kind:      kind,
		Limit:     limit,
		Offset:    offset,
		FetchedAt: time.Now(),
	}
	switch kind {
	case music.KindSong:
		out.Total = body.Result.SongCount
		out.HasMore = body.Result.HasMore
		out.Tracks = make([]music.Track, 0, len(body.Result.Songs))
		for _, hit := range body.Result.Songs {
			out.Tracks = append(out.Tracks, normalizeSong(hit))
		}
	case music.KindAlbum:
		out.Total = body.Result.AlbumCount
		out.Albums = make([]music.AlbumRef, 0, len(body.Result.Albums))
		for _, hit := range body.Result.Albums {
			album := music.AlbumRef{
				ID:         strconv.FormatInt(hit.ID, 10),
				Name:       hit.Name,
				CoverURL:   hit.PicURL,
				TrackCount: hit.Size,
				PublishMS:  hit.PublishMS,
			}
			for _, a := range hit.Artists {
				album.Artists = append(album.Artists, music.Artist{ID: strconv.FormatInt(a.ID, 10), Name: a.Name})
			}
			out.Albums = append(out.Albums, album)
		}
	case music.KindArtist:
		out.Total = body.Result.ArtistCount
		out.Artists = make([]music.ArtistDetail, 0, len(body.Result.Artists))
		for _, hit := range body.Result.Artists {
			out.Artists = append(out.Artists, music.ArtistDetail{
				ID:        strconv.FormatInt(hit.ID, 10),
				Name:      hit.Name,
				AvatarURL: hit.PicURL,
				Aliases:   hit.Alias,
				AlbumSize: hit.AlbumSize,
			})
		}
	case music.KindPlaylist:
		out.Total = body.Result.PlaylistCount
		out.Playlists = make([]music.PlaylistRef, 0, len(body.Result.Playlists))
		for _, hit := range body.Result.Playlists {
			out.Playlists = append(out.Playlists, music.PlaylistRef{
				ID:          strconv.FormatInt(hit.ID, 10),
				Name:        hit.Name,
				CoverURL:    hit.CoverImgURL,
				TrackCount:  hit.TrackCount,
				Creator:     hit.Creator.Nickname,
				Description: hit.Description,
			})
		}
	}
	return out, nil
}

func normalizeSong(hit songHit) music.Track {
	track := music.Track{
		Provider:   ProviderID,
		ID:         strconv.FormatInt(hit.ID, 10),
		Title:      hit.Name,
		DurationMS: hit.DT,
		Fee:        hit.Fee,
		Playable:   hit.Fee == 0 || hit.Fee == 8,
	}

	// 优先 cloudsearch 的 ar/al/dt，回退到 /search 的 artists/album/duration。
	artists := hit.Ar
	if len(artists) == 0 {
		artists = hit.Artists
	}
	for _, a := range artists {
		track.Artists = append(track.Artists, music.Artist{ID: strconv.FormatInt(a.ID, 10), Name: a.Name})
	}

	track.Album = music.AlbumRef{ID: strconv.FormatInt(hit.Al.ID, 10), Name: hit.Al.Name, CoverURL: hit.Al.PicURL}
	if track.Album.Name == "" && hit.Album.Name != "" {
		track.Album = music.AlbumRef{
			ID:       strconv.FormatInt(hit.Album.ID, 10),
			Name:     hit.Album.Name,
			CoverURL: hit.Album.PicURL,
		}
	}
	if track.DurationMS == 0 {
		track.DurationMS = hit.Duration
	}

	track.Aliases = hit.Alia
	if len(track.Aliases) == 0 {
		track.Aliases = hit.Alias
	}

	mv := hit.MV
	if mv == 0 {
		mv = hit.MVID
	}
	if mv > 0 {
		track.MV = strconv.FormatInt(mv, 10)
	}
	return track
}

/* -------------------------------------------------------------------- raw */

// Raw forwards an arbitrary upstream route. It is the escape hatch that keeps
// all 459 api-enhanced routes reachable (歌词、播放地址、歌单、评论、云盘……).
func (p *Provider) Raw(ctx context.Context, cookie string, req music.RawRequest) (*music.RawResponse, error) {
	route := strings.Trim(strings.TrimSpace(req.Route), "/")
	if route == "" {
		return nil, music.ErrBadRequest("缺少上游路由")
	}
	if !routePattern.MatchString(route) || strings.Contains(route, "..") {
		return nil, music.ErrBadRequest("非法的上游路由 %q", req.Route)
	}

	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}

	reply, err := p.client.Call(ctx, cookie, method, route, req.Query, req.Body, req.ContentType)
	if err != nil {
		return nil, err
	}
	return &music.RawResponse{
		Status:      reply.Status,
		ContentType: reply.ContentType,
		Body:        reply.Body,
		Cookie:      reply.Cookie,
		URL:         reply.URL,
	}, nil
}

/* ---------------------------------------------------------------- helpers */

func decode(reply *Reply, target any) error {
	if len(reply.Body) == 0 {
		return music.NewError(http.StatusBadGateway, music.CodeUpstreamError, "上游返回空响应")
	}
	if err := json.Unmarshal(reply.Body, target); err != nil {
		return music.WrapError(http.StatusBadGateway, music.CodeUpstreamError, err,
			"解析上游响应失败（HTTP %d）: %s", reply.Status, truncate(string(reply.Body), 200))
	}
	return nil
}

func upstreamError(reply *Reply, action string) error {
	return music.NewError(http.StatusBadGateway, music.CodeUpstreamError,
		"%s（HTTP %d）: %s", action, reply.Status, truncate(string(reply.Body), 200))
}

// riskError 把网易云风控（-460 太频繁 / -462 需要验证）翻译成客户端能处理的错误。
func riskError(code int, message string, data *riskData) *music.Error {
	if message == "" {
		message = fmt.Sprintf("上游返回 code=%d", code)
	}
	hint := ""
	if link := data.Link(); link != "" {
		hint = "；完成验证：" + link
	}
	return music.NewError(http.StatusTooManyRequests, music.CodeRiskControl,
		"网易云风控拦截（code=%d）：%s%s", code, message, hint).WithProvider(ProviderID)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
