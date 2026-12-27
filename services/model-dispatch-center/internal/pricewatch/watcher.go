package pricewatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	DefaultGoodPutCatalogURL = "https://goodputai.cn/api/v1/public/models"
	DefaultGoodPutInterval   = 10 * time.Minute
	DefaultKiePricingURL     = "https://kie.ai/pricing"
	DefaultKieDetailBaseURL  = "https://kie.ai"
	DefaultKieInterval       = 30 * time.Minute

	goodPutMetaKey          = "pricewatch:goodput:v1"
	kieMetaKey              = "pricewatch:kie:v1"
	maxResponseBytes        = 4 << 20
	fetchFailureAlertStreak = 3
	priceWatchUserAgent     = "Mozilla/5.0 (compatible; Sub2API-PriceWatch/1.0)"
)

var DefaultGoodPutModels = []string{
	"minimax/h3",
	"minimax/h3-fast",
	"wan/wan2.7-image",
	"wan/wan2.7-t2v",
	"wan/wan2.7-i2v",
	"wan/wan2.7-r2v",
	"wan/wan3.0-video",
	"wan/wan3.0-video-prime",
}

type kieIndexTarget struct {
	Key       string
	MatchName string
	MatchHref string
	Label     string
}

type kieDetailTarget struct {
	PagePath string
	UserPath string
	Path     string
	Label    string
}

var defaultKieIndexTargets = []kieIndexTarget{
	{Key: "index:seedream-5-5", MatchName: "seedream 5.5", MatchHref: "/seedream-5-5", Label: "Kie Seedream 5.5"},
	{Key: "index:wan-2-7-image", MatchName: "wan 2.7 image", MatchHref: "/wan-2-7-image", Label: "Kie Wan 2.7 Image"},
	{Key: "index:wan-2-7-image-pro", MatchName: "wan 2.7 image pro", MatchHref: "/wan-2-7-image", Label: "Kie Wan 2.7 Image Pro"},
	{Key: "index:suno", MatchName: "suno", MatchHref: "/music-api", Label: "Kie Suno Music"},
}

var defaultKieDetailTargets = []kieDetailTarget{
	{PagePath: "/seedream-5-5", UserPath: "seedream", Path: "5-5-text-to-image", Label: "Seedream 5.5 文生图"},
	{PagePath: "/seedream-5-5", UserPath: "seedream", Path: "5-5-image-to-image", Label: "Seedream 5.5 图生图"},
	{PagePath: "/wan-2-7-image", UserPath: "wan", Path: "2-7-image", Label: "Wan 2.7 Image"},
	{PagePath: "/wan-2-7-image", UserPath: "wan", Path: "2-7-image-pro", Label: "Wan 2.7 Image Pro"},
	{PagePath: "/music-api", UserPath: "ai-music-api", Path: "generate", Label: "Suno Generate Music"},
}

// Store persists observe-only price baselines in the dispatch center SQLite meta table.
type Store interface {
	Meta(key string) (string, error)
	Set(key, value string) error
}

// Notifier delivers alert messages (implemented by *feishu.Service).
type Notifier interface {
	Alert(ctx context.Context, text string) error
}

type Config struct {
	Enabled                    bool
	SuppressCoveredPriceAlerts bool
	GoodPutDisabled            bool
	GoodPutCatalogURL          string
	GoodPutInterval            time.Duration
	GoodPutModels              []string
	KieDisabled                bool
	KiePricingURL              string
	KieDetailBaseURL           string
	KieInterval                time.Duration
	KieProxy                   string
}

func (c Config) normalized() Config {
	if strings.TrimSpace(c.GoodPutCatalogURL) == "" {
		c.GoodPutCatalogURL = DefaultGoodPutCatalogURL
	}
	if c.GoodPutInterval <= 0 {
		c.GoodPutInterval = DefaultGoodPutInterval
	}
	if len(c.GoodPutModels) == 0 {
		c.GoodPutModels = append([]string(nil), DefaultGoodPutModels...)
	}
	if strings.TrimSpace(c.KiePricingURL) == "" {
		c.KiePricingURL = DefaultKiePricingURL
	}
	if strings.TrimSpace(c.KieDetailBaseURL) == "" {
		c.KieDetailBaseURL = DefaultKieDetailBaseURL
	}
	c.KieDetailBaseURL = strings.TrimRight(c.KieDetailBaseURL, "/")
	if c.KieInterval <= 0 {
		c.KieInterval = DefaultKieInterval
	}
	return c
}

type Watcher struct {
	HTTP    *http.Client
	KieHTTP *http.Client
	Store   Store
	Notify  Notifier
	Config  Config
	Now     func() time.Time

	mu              sync.Mutex
	goodPutFailures int
	goodPutDownSent bool
	kieFailures     int
	kieDownSent     bool
}

func New(httpClient *http.Client, st Store, notify Notifier, cfg Config) *Watcher {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	return &Watcher{
		HTTP:   httpClient,
		Store:  st,
		Notify: notify,
		Config: cfg.normalized(),
		Now:    time.Now,
	}
}

func (w *Watcher) kieClient() *http.Client {
	if w != nil && w.KieHTTP != nil {
		return w.KieHTTP
	}
	return w.HTTP
}

func (w *Watcher) now() time.Time {
	if w != nil && w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

// Run executes observe-only upstream price monitoring loops until ctx is canceled.
// It never writes back to the main Sub2API site; it only sends Feishu alerts on change.
func (w *Watcher) Run(ctx context.Context) {
	if w == nil || !w.Config.Enabled || w.Store == nil || w.Notify == nil {
		return
	}
	var wg sync.WaitGroup
	if !w.Config.GoodPutDisabled {
		wg.Go(func() { w.runLoop(ctx, "goodput", w.Config.GoodPutInterval, w.CheckGoodPutOnce) })
	}
	if !w.Config.KieDisabled {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.runLoop(ctx, "kie", w.Config.KieInterval, w.CheckKieOnce)
		}()
	}
	wg.Wait()
}

func (w *Watcher) runLoop(ctx context.Context, name string, interval time.Duration, fn func(context.Context) error) {
	if err := fn(ctx); err != nil && ctx.Err() == nil {
		log.Printf("pricewatch[%s]: initial check error: %v", name, err)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := fn(ctx); err != nil && ctx.Err() == nil {
				log.Printf("pricewatch[%s]: check error: %v", name, err)
			}
		}
	}
}

// --- GoodPut Snapshot & Diff ---

type GoodPutMeterSnapshot struct {
	Meter         string `json:"meter"`
	Unit          string `json:"unit"`
	PricingMode   string `json:"pricing_mode,omitempty"`
	PricePerUnit  string `json:"price_per_unit"`
	ListPrice     string `json:"list_price_per_unit,omitempty"`
	DiscountRatio string `json:"discount_ratio,omitempty"`
}

type GoodPutModelSnapshot struct {
	Model    string                 `json:"model"`
	Present  bool                   `json:"present"`
	Currency string                 `json:"currency,omitempty"`
	Mode     string                 `json:"mode,omitempty"`
	Meters   []GoodPutMeterSnapshot `json:"meters,omitempty"`
}

type GoodPutSnapshot struct {
	CheckedAt string                          `json:"checked_at"`
	Models    map[string]GoodPutModelSnapshot `json:"models"`
}

func (w *Watcher) FetchGoodPutSnapshot(ctx context.Context) (GoodPutSnapshot, error) {
	raw, err := w.fetchURL(ctx, w.Config.GoodPutCatalogURL, "application/json")
	if err != nil {
		return GoodPutSnapshot{}, err
	}
	return parseGoodPutSnapshot(raw, w.Config.GoodPutModels, w.now())
}

func (w *Watcher) CheckGoodPutOnce(ctx context.Context) error {
	current, err := w.FetchGoodPutSnapshot(ctx)
	if err != nil {
		w.recordFailure(ctx, "GoodPut 上游价目", &w.goodPutFailures, &w.goodPutDownSent, err)
		return err
	}
	w.recordRecovery(ctx, "GoodPut 上游价目", &w.goodPutFailures, &w.goodPutDownSent)

	prevRaw, err := w.Store.Meta(goodPutMetaKey)
	if err != nil {
		return err
	}
	var prev GoodPutSnapshot
	if json.Unmarshal([]byte(prevRaw), &prev) != nil {
		prev = GoodPutSnapshot{}
	}

	changes, highRisk := diffGoodPutSnapshots(prev, current, w.Config.GoodPutModels, w.Config.SuppressCoveredPriceAlerts)
	if len(changes) > 0 {
		header := "📊 [上游价目变动] GoodPut 价格/折扣发生变化（仅提醒，未自动改价）"
		if highRisk {
			header = "🚨 [高危 · 防倒挂告警] GoodPut 上游涨价/折扣变更或模型下架！"
		}
		var sb strings.Builder
		sb.WriteString(header)
		sb.WriteString("\n渠道：GoodPut (goodputai.cn)")
		sb.WriteString("\n时间：" + formatCST(w.now()))
		sb.WriteString("\n\n变动明细：")
		for _, line := range changes {
			sb.WriteString("\n• " + line)
		}
		sb.WriteString("\n\n说明：监控为只读模式，不会自动修改线上售价；请尽快评估是否需要调价或切流。")
		if err := w.Notify.Alert(ctx, sb.String()); err != nil {
			return err
		}
	}
	return w.saveJSON(goodPutMetaKey, current)
}

func parseGoodPutSnapshot(raw []byte, watched []string, now time.Time) (GoodPutSnapshot, error) {
	var catalog struct {
		Models []struct {
			PublicModel string `json:"public_model"`
			Price       struct {
				Mode        string `json:"mode"`
				Currency    string `json:"currency"`
				MeterPrices []struct {
					Meter         string `json:"meter"`
					Unit          string `json:"unit"`
					PricingMode   string `json:"pricing_mode"`
					PricePerUnit  string `json:"price_per_unit"`
					ListPrice     string `json:"list_price_per_unit"`
					DiscountRatio string `json:"discount_ratio"`
				} `json:"meter_prices"`
			} `json:"price"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &catalog); err != nil || len(catalog.Models) == 0 {
		return GoodPutSnapshot{}, errors.New("goodput catalog JSON malformed or empty")
	}
	byID := make(map[string]GoodPutModelSnapshot, len(catalog.Models))
	for _, item := range catalog.Models {
		id := strings.TrimSpace(item.PublicModel)
		if id == "" {
			continue
		}
		meters := make([]GoodPutMeterSnapshot, 0, len(item.Price.MeterPrices))
		for _, m := range item.Price.MeterPrices {
			meters = append(meters, GoodPutMeterSnapshot{
				Meter:         strings.TrimSpace(m.Meter),
				Unit:          strings.TrimSpace(m.Unit),
				PricingMode:   strings.TrimSpace(m.PricingMode),
				PricePerUnit:  normalizeDecimal(m.PricePerUnit),
				ListPrice:     normalizeDecimal(m.ListPrice),
				DiscountRatio: normalizeDecimal(m.DiscountRatio),
			})
		}
		sort.Slice(meters, func(i, j int) bool { return meters[i].Meter < meters[j].Meter })
		byID[id] = GoodPutModelSnapshot{
			Model:    id,
			Present:  true,
			Currency: strings.ToUpper(strings.TrimSpace(item.Price.Currency)),
			Mode:     strings.TrimSpace(item.Price.Mode),
			Meters:   meters,
		}
	}
	snap := GoodPutSnapshot{
		CheckedAt: now.UTC().Format(time.RFC3339),
		Models:    make(map[string]GoodPutModelSnapshot, len(watched)),
	}
	for _, id := range watched {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if found, ok := byID[id]; ok {
			snap.Models[id] = found
		} else {
			snap.Models[id] = GoodPutModelSnapshot{Model: id, Present: false}
		}
	}
	return snap, nil
}

func diffGoodPutSnapshots(prev, curr GoodPutSnapshot, order []string, suppressCovered ...bool) ([]string, bool) {
	suppress := len(suppressCovered) > 0 && suppressCovered[0]
	var changes []string
	highRisk := false
	for _, id := range order {
		oldM, hasOld := prev.Models[id]
		newM := curr.Models[id]
		if (!hasOld || oldM.Present) && !newM.Present {
			highRisk = true
			changes = append(changes, fmt.Sprintf("%s：模型已从 GoodPut 目录消失/下架", id))
			continue
		}
		meters := goodPutMeters(id)
		quote := goodPutQuote(id, newM)
		if newM.Present && meters != nil && quote.UnparsedReason != "" && (!oldM.Present || goodPutQuote(id, oldM).UnparsedReason != quote.UnparsedReason) {
			highRisk = true
			changes = append(changes, id+" 价格解析异常："+quote.UnparsedReason)
		}
		if !hasOld {
			continue
		}
		if !oldM.Present && newM.Present {
			changes = append(changes, fmt.Sprintf("%s：模型重新上架（%s）", id, formatGoodPutMeters(newM.Meters)))
			continue
		}
		if !oldM.Present && !newM.Present {
			continue
		}
		if oldM.Currency != newM.Currency || oldM.Mode != newM.Mode {
			highRisk = true
			changes = append(changes, fmt.Sprintf("%s：计费模式/币种变更（%s/%s → %s/%s）", id, oldM.Mode, oldM.Currency, newM.Mode, newM.Currency))
		}
		oldByMeter := make(map[string]GoodPutMeterSnapshot, len(oldM.Meters))
		for _, m := range oldM.Meters {
			oldByMeter[m.Meter] = m
		}
		newByMeter := make(map[string]GoodPutMeterSnapshot, len(newM.Meters))
		for _, m := range newM.Meters {
			newByMeter[m.Meter] = m
		}
		seen := map[string]bool{}
		var meterNames []string
		for k := range oldByMeter {
			seen[k] = true
			meterNames = append(meterNames, k)
		}
		for k := range newByMeter {
			if !seen[k] {
				meterNames = append(meterNames, k)
			}
		}
		sort.Strings(meterNames)
		for _, mk := range meterNames {
			om, okOld := oldByMeter[mk]
			nm, okNew := newByMeter[mk]
			if okOld && !okNew {
				highRisk = true
				changes = append(changes, fmt.Sprintf("%s [%s]：计费项被移除（原 ¥%s/%s）", id, mk, om.PricePerUnit, om.Unit))
				continue
			}
			if !okOld && okNew {
				changes = append(changes, fmt.Sprintf("%s [%s]：新增计费项 ¥%s/%s%s", id, mk, nm.PricePerUnit, nm.Unit, formatDiscountTag(nm.DiscountRatio)))
				continue
			}
			// A promotion ending (meter_discount -> meter) changes price, not the billing basis.
			if om.Unit != nm.Unit || strings.TrimSuffix(om.PricingMode, "_discount") != strings.TrimSuffix(nm.PricingMode, "_discount") {
				highRisk = true
				changes = append(changes, fmt.Sprintf("%s [%s] 计费单位/模式变更：%s/%s → %s/%s", id, mk, om.Unit, om.PricingMode, nm.Unit, nm.PricingMode))
				continue
			}
			if suppress && meters[mk] != "" && quote.UnparsedReason == "" || om.PricePerUnit == nm.PricePerUnit && om.DiscountRatio == nm.DiscountRatio && om.ListPrice == nm.ListPrice {
				continue
			}
			dir := "变动"
			if cmp, ok := compareDecimals(nm.PricePerUnit, om.PricePerUnit); ok {
				if cmp > 0 {
					highRisk = true
					dir = "🔺涨价"
				} else if cmp < 0 {
					dir = "📉降价"
				}
			}
			if om.DiscountRatio != "" && (nm.DiscountRatio == "" || decimalGreater(nm.DiscountRatio, om.DiscountRatio)) {
				highRisk = true
				if dir == "变动" {
					dir = "⚠️折扣缩小/取消"
				}
			}
			changes = append(changes, fmt.Sprintf(
				"%s [%s] %s：¥%s/%s%s → ¥%s/%s%s",
				id, mk, dir,
				om.PricePerUnit, om.Unit, formatDiscountTag(om.DiscountRatio),
				nm.PricePerUnit, nm.Unit, formatDiscountTag(nm.DiscountRatio),
			))
		}
	}
	return changes, highRisk
}

func formatGoodPutMeters(meters []GoodPutMeterSnapshot) string {
	parts := make([]string, 0, len(meters))
	for _, m := range meters {
		parts = append(parts, fmt.Sprintf("%s=¥%s/%s%s", m.Meter, m.PricePerUnit, m.Unit, formatDiscountTag(m.DiscountRatio)))
	}
	return strings.Join(parts, ", ")
}

func formatDiscountTag(ratio string) string {
	ratio = strings.TrimSpace(ratio)
	if ratio == "" {
		return "（无折扣）"
	}
	return fmt.Sprintf("（折扣系数 %s）", ratio)
}

// --- Kie.ai Snapshot & Diff (pricing only, no balance monitoring) ---

type KieItemSnapshot struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Present     bool   `json:"present"`
	FromCredits string `json:"from_credits,omitempty"`
	FromUSD     string `json:"from_usd,omitempty"`
	Unit        string `json:"unit,omitempty"`
	Variants    int    `json:"variants,omitempty"`
	PricingText string `json:"pricing_text,omitempty"`
	Numbers     string `json:"numbers,omitempty"`
}

type KieSnapshot struct {
	CheckedAt string                     `json:"checked_at"`
	Items     map[string]KieItemSnapshot `json:"items"`
}

var (
	errPageGone           = errors.New("page gone")
	nextDataScriptPattern = regexp.MustCompile(`(?s)<script\s+id="__NEXT_DATA__"\s+type="application/json"[^>]*>(.*?)</script>`)
	kieCreditNumPattern   = regexp.MustCompile(`(?i)\b([0-9]+(?:\.[0-9]+)?)\s*credits?\b`)
	kieUSDNumPattern      = regexp.MustCompile(`\$([0-9]+(?:\.[0-9]+)?)`)
)

func (w *Watcher) FetchKieSnapshot(ctx context.Context) (KieSnapshot, error) {
	client := w.kieClient()
	pricingHTML, err := w.fetchURLWithClient(ctx, client, w.Config.KiePricingURL, "text/html")
	if err != nil {
		return KieSnapshot{}, err
	}
	detailPages := map[string][]byte{}
	for _, target := range defaultKieDetailTargets {
		if _, loaded := detailPages[target.PagePath]; loaded {
			continue
		}
		pageHTML, pageErr := w.fetchURLWithClient(ctx, client, w.Config.KieDetailBaseURL+target.PagePath, "text/html")
		if errors.Is(pageErr, errPageGone) {
			detailPages[target.PagePath] = nil // Distinct from a transient network failure.
			continue
		}
		if pageErr != nil {
			return KieSnapshot{}, pageErr
		}
		detailPages[target.PagePath] = pageHTML
	}

	return parseKieSnapshot(pricingHTML, detailPages, w.now())
}

func (w *Watcher) CheckKieOnce(ctx context.Context) error {
	current, err := w.FetchKieSnapshot(ctx)
	if err != nil {
		w.recordFailure(ctx, "Kie.ai 上游价目", &w.kieFailures, &w.kieDownSent, err)
		return err
	}
	w.recordRecovery(ctx, "Kie.ai 上游价目", &w.kieFailures, &w.kieDownSent)

	prevRaw, err := w.Store.Meta(kieMetaKey)
	if err != nil {
		return err
	}
	var prev KieSnapshot
	if json.Unmarshal([]byte(prevRaw), &prev) != nil {
		prev = KieSnapshot{}
	}

	changes, highRisk := diffKieSnapshots(prev, current, w.Config.SuppressCoveredPriceAlerts)
	if len(changes) > 0 {
		header := "📊 [上游价目变动] Kie.ai 定价发生变化（仅提醒，未自动改价）"
		if highRisk {
			header = "🚨 [高危 · 防倒挂告警] Kie.ai 上游涨价/规格变动或模型下架！"
		}
		var sb strings.Builder
		sb.WriteString(header)
		sb.WriteString("\n渠道：Kie.ai (kie.ai) · 覆盖 Suno / Seedream 5.5 / Wan 2.7")
		sb.WriteString("\n时间：" + formatCST(w.now()))
		sb.WriteString("\n\n变动明细：")
		for _, line := range changes {
			sb.WriteString("\n• " + line)
		}
		sb.WriteString("\n\n说明：监控为只读模式（Kie.ai 余额由官方告警监控），请及时核查是否需要调整售价。")
		if err := w.Notify.Alert(ctx, sb.String()); err != nil {
			return err
		}
	}
	return w.saveJSON(kieMetaKey, current)
}

func extractNextDataJSON(html []byte) ([]byte, error) {
	m := nextDataScriptPattern.FindSubmatch(html)
	if len(m) < 2 || len(m[1]) == 0 {
		return nil, errors.New("missing __NEXT_DATA__ script block")
	}
	return m[1], nil
}

func parseKieSnapshot(pricingHTML []byte, detailPages map[string][]byte, now time.Time) (KieSnapshot, error) {
	pricingRaw, err := extractNextDataJSON(pricingHTML)
	if err != nil {
		return KieSnapshot{}, fmt.Errorf("kie pricing page: %w", err)
	}
	var pricingData struct {
		Props struct {
			PageProps struct {
				PricingIndex struct {
					Rows []struct {
						Name        string `json:"name"`
						Href        string `json:"href"`
						FromUSD     string `json:"fromUsd"`
						FromCredits string `json:"fromCredits"`
						Unit        string `json:"unit"`
						Variants    int    `json:"variants"`
					} `json:"rows"`
				} `json:"pricingIndex"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal(pricingRaw, &pricingData); err != nil || len(pricingData.Props.PageProps.PricingIndex.Rows) == 0 {
		return KieSnapshot{}, errors.New("kie pricingIndex.rows empty or malformed")
	}

	items := make(map[string]KieItemSnapshot, len(defaultKieIndexTargets)+len(defaultKieDetailTargets))
	for _, target := range defaultKieIndexTargets {
		snap := KieItemSnapshot{Key: target.Key, Label: target.Label, Present: false}
		for _, row := range pricingData.Props.PageProps.PricingIndex.Rows {
			if strings.EqualFold(strings.TrimSpace(row.Name), target.MatchName) &&
				strings.EqualFold(strings.TrimSpace(row.Href), target.MatchHref) {
				snap.Present = true
				snap.FromCredits = normalizeDecimal(row.FromCredits)
				snap.FromUSD = normalizeDecimal(row.FromUSD)
				snap.Unit = strings.TrimSpace(row.Unit)
				snap.Variants = row.Variants
				break
			}
		}
		items[target.Key] = snap
	}

	type groupEntry struct {
		UserPath    string `json:"userPath"`
		Path        string `json:"path"`
		PricingDesc string `json:"pricingDesc"`
	}
	parsedPages := make(map[string][]groupEntry, len(detailPages))
	for pagePath, pageHTML := range detailPages {
		if pageHTML == nil {
			continue
		}
		raw, extractErr := extractNextDataJSON(pageHTML)
		if extractErr != nil {
			return KieSnapshot{}, fmt.Errorf("kie detail %s: %w", pagePath, extractErr)
		}
		var pageData struct {
			Props struct {
				PageProps struct {
					PageData struct {
						GroupData []groupEntry `json:"groupData"`
					} `json:"pageData"`
				} `json:"pageProps"`
			} `json:"props"`
		}
		if err := json.Unmarshal(raw, &pageData); err != nil {
			return KieSnapshot{}, fmt.Errorf("kie detail %s: groupData empty or malformed", pagePath)
		}
		parsedPages[pagePath] = pageData.Props.PageProps.PageData.GroupData
	}

	for _, target := range defaultKieDetailTargets {
		key := fmt.Sprintf("detail:%s/%s", target.UserPath, target.Path)
		snap := KieItemSnapshot{Key: key, Label: target.Label, Present: false}
		for _, entry := range parsedPages[target.PagePath] {
			if strings.EqualFold(strings.TrimSpace(entry.UserPath), target.UserPath) &&
				strings.EqualFold(strings.TrimSpace(entry.Path), target.Path) {
				clean := collapseWhitespace(entry.PricingDesc)
				snap.Present = true
				snap.PricingText = clean
				snap.Numbers = extractKiePricingNumbers(clean)
				break
			}
		}
		items[key] = snap
	}

	return KieSnapshot{
		CheckedAt: now.UTC().Format(time.RFC3339),
		Items:     items,
	}, nil
}

func extractKiePricingNumbers(desc string) string {
	var parts []string
	for _, m := range kieCreditNumPattern.FindAllStringSubmatch(desc, -1) {
		if len(m) >= 2 {
			parts = append(parts, normalizeDecimal(m[1])+"cr")
		}
	}
	for _, m := range kieUSDNumPattern.FindAllStringSubmatch(desc, -1) {
		if len(m) >= 2 {
			parts = append(parts, "$"+normalizeDecimal(m[1]))
		}
	}
	return strings.Join(parts, ",")
}

func diffKieSnapshots(prev, curr KieSnapshot, suppressCovered ...bool) ([]string, bool) {
	suppress := len(suppressCovered) > 0 && suppressCovered[0]
	keys := make([]string, 0, len(curr.Items))
	for k := range curr.Items {
		keys = append(keys, k)
	}
	for k := range prev.Items {
		if _, ok := curr.Items[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	var changes []string
	highRisk := false
	for _, k := range keys {
		oldItem, hasOld := prev.Items[k]
		newItem := curr.Items[k]
		if newItem.Label == "" {
			newItem.Label = oldItem.Label
		}
		if (!hasOld || oldItem.Present) && !newItem.Present {
			highRisk = true
			changes = append(changes, fmt.Sprintf("%s：页面条目消失或已下架", newItem.Label))
			continue
		}
		if strings.HasPrefix(k, "detail:") && newItem.Present {
			q := kieQuote(k, newItem)
			if q.UnparsedReason != "" && (!oldItem.Present || kieQuote(k, oldItem).UnparsedReason != q.UnparsedReason || oldItem.Numbers != newItem.Numbers) {
				highRisk = true
				changes = append(changes, fmt.Sprintf("%s 价格解析异常：%s [%s]", newItem.Label, q.UnparsedReason, newItem.Numbers))
				continue
			}
			if suppress && oldItem.Present && coveredKieChange(k, oldItem, newItem, curr) {
				continue
			}
		}
		if !hasOld {
			continue
		}
		if !oldItem.Present && newItem.Present {
			changes = append(changes, fmt.Sprintf("%s：条目重新恢复上架", newItem.Label))
			continue
		}
		if !oldItem.Present && !newItem.Present {
			continue
		}
		if strings.HasPrefix(k, "index:") {
			detail, known := kieCoverage[k]
			covered := known && curr.Items[detail].Present
			if detail == seedream {
				// An index change may be the undispatched input-image charge.
				covered = covered && !suppress && curr.Items[seedreamEdit].Present
			}
			if oldItem.Unit == newItem.Unit && (covered || oldItem.FromCredits == newItem.FromCredits && oldItem.FromUSD == newItem.FromUSD) {
				continue
			}
			dir := "变动"
			if cmp, ok := compareDecimals(newItem.FromCredits, oldItem.FromCredits); ok {
				if cmp > 0 {
					highRisk = true
					dir = "🔺起价上涨"
				} else if cmp < 0 {
					dir = "📉起价下降"
				}
			}
			if oldItem.Unit != newItem.Unit {
				highRisk = true
			}
			changes = append(changes, fmt.Sprintf(
				"%s %s：%s credits ($%s, %s, %d档) → %s credits ($%s, %s, %d档)",
				newItem.Label, dir,
				oldItem.FromCredits, oldItem.FromUSD, oldItem.Unit, oldItem.Variants,
				newItem.FromCredits, newItem.FromUSD, newItem.Unit, newItem.Variants,
			))
			continue
		}
		// Detail page endpoint: alert whenever extracted credit/USD numbers change
		// (ignores purely cosmetic copy edits that do not change any price numbers).
		if oldItem.Numbers != newItem.Numbers {
			highRisk = true
			changes = append(changes, fmt.Sprintf(
				"%s 价格数值变动：[%s] → [%s]\n  最新说明：%s",
				newItem.Label, oldItem.Numbers, newItem.Numbers, truncateRunes(newItem.PricingText, 240),
			))
		}
	}
	return changes, highRisk
}

// --- Common Helpers ---

func (w *Watcher) fetchURL(ctx context.Context, rawURL, accept string) ([]byte, error) {
	return w.fetchURLWithClient(ctx, w.HTTP, rawURL, accept)
}

func (w *Watcher) fetchURLWithClient(ctx context.Context, client *http.Client, rawURL, accept string) ([]byte, error) {
	if client == nil {
		client = w.HTTP
	}
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", priceWatchUserAgent)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return nil, fmt.Errorf("%w: HTTP %d from %s", errPageGone, resp.StatusCode, rawURL)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %d from %s", resp.StatusCode, rawURL)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxResponseBytes {
		return nil, fmt.Errorf("invalid response body size from %s", rawURL)
	}
	return data, nil
}

func (w *Watcher) saveJSON(key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.Store.Set(key, string(raw))
}

func (w *Watcher) recordFailure(ctx context.Context, source string, counter *int, sent *bool, err error) {
	w.mu.Lock()
	*counter++
	streak := *counter
	shouldNotify := streak >= fetchFailureAlertStreak && !*sent
	if shouldNotify {
		*sent = true
	}
	w.mu.Unlock()
	if shouldNotify {
		msg := fmt.Sprintf(
			"⚠️ [价格监控异常] %s 连续 %d 次拉取/解析失败\n时间：%s\n原因：%s\n提示：请检查上游页面结构或网络连通性，避免价格变动漏报。",
			source, streak, formatCST(w.now()), truncateRunes(err.Error(), 200),
		)
		if sendErr := w.Notify.Alert(ctx, msg); sendErr != nil {
			w.mu.Lock()
			*sent = false
			w.mu.Unlock()
		}
	}
}

func (w *Watcher) recordRecovery(ctx context.Context, source string, counter *int, sent *bool) {
	w.mu.Lock()
	wasDown := *sent
	*counter = 0
	*sent = false
	w.mu.Unlock()
	if wasDown {
		msg := fmt.Sprintf("✅ [价格监控恢复] %s 已恢复正常采集（%s）", source, formatCST(w.now()))
		_ = w.Notify.Alert(ctx, msg)
	}
}

func normalizeDecimal(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	r, ok := new(big.Rat).SetString(raw)
	if !ok {
		return raw
	}
	s := r.FloatString(18)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
	}
	return s
}

func compareDecimals(a, b string) (int, bool) {
	ra, okA := new(big.Rat).SetString(strings.TrimSpace(a))
	rb, okB := new(big.Rat).SetString(strings.TrimSpace(b))
	if !okA || !okB {
		return 0, false
	}
	return ra.Cmp(rb), true
}

func decimalGreater(a, b string) bool {
	cmp, ok := compareDecimals(a, b)
	return ok && cmp > 0
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "..."
}

func formatCST(t time.Time) string {
	cst := time.FixedZone("CST", 8*3600)
	return t.In(cst).Format("2006-01-02 15:04:05 CST")
}
