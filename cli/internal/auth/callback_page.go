package auth

import (
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type callbackPageKind string

const (
	callbackKindSuccess   callbackPageKind = "success"
	callbackKindCancelled callbackPageKind = "cancelled"
	callbackKindError     callbackPageKind = "error"
)

type callbackPageData struct {
	Kind       callbackPageKind
	Chinese    bool
	SiteName   string
	DeviceName string
	Profile    string
	ServerHost string
	ManageURL  string
	ErrorCode  string
	ErrorDesc  string
}

func writeCallbackPage(w http.ResponseWriter, statusCode int, data callbackPageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'")
	w.WriteHeader(statusCode)
	_, _ = w.Write([]byte(renderCallbackPage(data)))
}

func sanitizeSiteName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.Contains(strings.ToLower(trimmed), "sub2") {
		return ""
	}
	return trimmed
}

func resolveDisplaySiteName(siteName, serverHost string, chinese bool) string {
	if name := sanitizeSiteName(siteName); name != "" {
		return name
	}
	host := strings.TrimSpace(serverHost)
	if host != "" {
		h := host
		if splitHost, _, err := net.SplitHostPort(host); err == nil {
			h = splitHost
		}
		if h != "" && h != "localhost" && net.ParseIP(h) == nil && !strings.Contains(strings.ToLower(h), "sub2") {
			return h
		}
	}
	if chinese {
		return "创作工作台"
	}
	return "Creative Workspace"
}

func preferChinese(acceptLanguage string) bool {
	if strings.TrimSpace(acceptLanguage) == "" {
		return false
	}
	bestZh := -1.0
	bestEn := -1.0
	for _, part := range strings.Split(acceptLanguage, ",") {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}
		segments := strings.Split(item, ";")
		tag := strings.ToLower(strings.TrimSpace(segments[0]))
		q := 1.0
		for _, param := range segments[1:] {
			p := strings.TrimSpace(param)
			if strings.HasPrefix(strings.ToLower(p), "q=") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(p[2:]), 64); err == nil {
					q = parsed
				}
			}
		}
		if q <= 0 {
			continue
		}
		if tag == "zh" || strings.HasPrefix(tag, "zh-") {
			if q > bestZh {
				bestZh = q
			}
		} else if tag == "en" || strings.HasPrefix(tag, "en-") {
			if q > bestEn {
				bestEn = q
			}
		}
	}
	return bestZh > 0 && bestZh >= bestEn
}

func extractServerHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}

func buildManageDevicesURL(authorizationEndpoint string) string {
	u, err := url.Parse(strings.TrimSpace(authorizationEndpoint))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return ""
	}
	path := strings.TrimRight(u.Path, "/")
	const suffix = "/oauth/cli/authorize"
	if strings.HasSuffix(path, suffix) {
		path = strings.TrimSuffix(path, suffix) + "/settings/cli"
	} else {
		path = "/settings/cli"
	}
	return (&url.URL{
		Scheme: u.Scheme,
		Host:   u.Host,
		Path:   path,
	}).String()
}

func renderCallbackPage(data callbackPageData) string {
	langAttr := "en"
	if data.Chinese {
		langAttr = "zh-CN"
	}

	brandName := resolveDisplaySiteName(data.SiteName, data.ServerHost, data.Chinese)

	var (
		docTitle    string
		heading     string
		subtitle    string
		emblemClass string
		emblemSVG   string
		statusClass string
		statusTitle string
		statusHint  string
		closeLabel  string
		closeHint   string
		manageLabel string
		deviceLabel string
		profLabel   string
		serverLabel string
		reasonLabel string
		footerText  string
	)

	if data.Chinese {
		closeLabel = "关闭此页面"
		closeHint = "浏览器限制自动关闭标签页时，你可以直接手动关闭当前窗口。"
		manageLabel = "管理已授权设备"
		deviceLabel = "设备"
		profLabel = "配置档"
		serverLabel = "服务"
		reasonLabel = "详情"
	} else {
		closeLabel = "Close Tab"
		closeHint = "If your browser blocks auto-closing, you can safely close this tab manually."
		manageLabel = "Manage Authorized Devices"
		deviceLabel = "Device"
		profLabel = "Profile"
		serverLabel = "Server"
		reasonLabel = "Detail"
	}

	switch data.Kind {
	case callbackKindSuccess:
		emblemClass = "is-success"
		statusClass = "is-ready"
		emblemSVG = `<svg class="emblem-svg" viewBox="0 0 28 28" fill="none" aria-hidden="true">
          <path d="M6.5 14.5L11.75 19.75L21.5 9.25" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/>
        </svg>`
		if data.Chinese {
			docTitle = "授权成功 · " + brandName
			heading = "授权成功，已连接终端"
			subtitle = fmt.Sprintf("本地命令行已完成 %s 身份连接，现在可以关闭此页面并返回终端继续创作。", brandName)
			statusTitle = "本地终端已就绪"
			statusHint = "可返回终端继续操作"
			footerText = "凭证仅回传至本机回环端口，随时可在控制台撤销设备授权。"
		} else {
			docTitle = "Connected · " + brandName
			heading = "Terminal Connected"
			subtitle = fmt.Sprintf("Your local terminal is now connected to %s. You can close this tab and return to your terminal.", brandName)
			statusTitle = "Terminal ready"
			statusHint = "Return to continue"
			footerText = "Credentials returned locally to this machine. You can revoke access anytime from settings."
		}
	case callbackKindCancelled:
		emblemClass = "is-cancelled"
		statusClass = "is-idle"
		emblemSVG = `<svg class="emblem-svg" viewBox="0 0 28 28" fill="none" aria-hidden="true">
          <path d="M9.5 9.5L18.5 18.5M18.5 9.5L9.5 18.5" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"/>
        </svg>`
		if data.Chinese {
			docTitle = "已取消授权 · " + brandName
			heading = "已取消此次授权"
			subtitle = fmt.Sprintf("本次未向本地终端授予 %s 访问权限。如需重新登录，请回到终端再次发起授权。", brandName)
			statusTitle = "本次连接已取消"
			statusHint = "可返回终端重新发起"
			footerText = "本次未签发任何本地凭证，你的账号状态未发生变更。"
		} else {
			docTitle = "Authorization Cancelled · " + brandName
			heading = "Authorization Cancelled"
			subtitle = fmt.Sprintf("No %s access was granted to your local terminal. Return to your terminal whenever you want to try again.", brandName)
			statusTitle = "Connection cancelled"
			statusHint = "Retry from terminal"
			footerText = "No local credentials were issued. Your account remains unchanged."
		}
	default:
		emblemClass = "is-error"
		statusClass = "is-failed"
		emblemSVG = `<svg class="emblem-svg" viewBox="0 0 28 28" fill="none" aria-hidden="true">
          <path d="M14 9V15.2M14 19.2H14.01" stroke="currentColor" stroke-width="2.5" stroke-linecap="round"/>
        </svg>`
		if data.Chinese {
			docTitle = "授权未完成 · " + brandName
			heading = "授权校验未通过"
			switch data.ErrorCode {
			case "state_mismatch":
				subtitle = "安全校验状态不匹配，本次回调已被拦截。请回到终端重新发起登录。"
			case "missing_code":
				subtitle = "回调缺少有效的授权凭证，请回到终端重新发起登录。"
			default:
				subtitle = "此次终端登录未能完成，请回到终端重新发起登录。"
			}
			statusTitle = "未能建立连接"
			statusHint = "请返回终端重试"
			footerText = "本次回调未建立授权连接，请确认终端窗口后重新发起登录。"
		} else {
			docTitle = "Authorization Failed · " + brandName
			heading = "Authorization Failed"
			switch data.ErrorCode {
			case "state_mismatch":
				subtitle = "State verification did not match. Return to your terminal and start a fresh login."
			case "missing_code":
				subtitle = "Missing authorization code in callback. Return to your terminal and start a fresh login."
			default:
				subtitle = "Could not complete terminal sign-in. Return to your terminal and try again."
			}
			statusTitle = "Connection failed"
			statusHint = "Retry from terminal"
			footerText = "No connection was established. Return to your terminal to start a fresh sign-in."
		}
	}

	var metaRows strings.Builder
	if data.Kind == callbackKindSuccess {
		device := strings.TrimSpace(data.DeviceName)
		if device == "" {
			if data.Chinese {
				device = "本机终端"
			} else {
				device = "Local terminal"
			}
		}
		profile := normalizeProfile(data.Profile)
		metaRows.WriteString(`<dl class="meta-strip">`)
		metaRows.WriteString(fmt.Sprintf(`<div class="meta-row"><dt>%s</dt><dd>%s</dd></div>`, html.EscapeString(deviceLabel), html.EscapeString(device)))
		metaRows.WriteString(fmt.Sprintf(`<div class="meta-row"><dt>%s</dt><dd class="mono">%s</dd></div>`, html.EscapeString(profLabel), html.EscapeString(profile)))
		if host := strings.TrimSpace(data.ServerHost); host != "" && !strings.Contains(strings.ToLower(host), "sub2") {
			metaRows.WriteString(fmt.Sprintf(`<div class="meta-row"><dt>%s</dt><dd class="mono">%s</dd></div>`, html.EscapeString(serverLabel), html.EscapeString(host)))
		}
		metaRows.WriteString(`</dl>`)
	} else {
		diag := strings.TrimSpace(data.ErrorDesc)
		if diag == "" && strings.TrimSpace(data.ErrorCode) != "" && data.ErrorCode != "access_denied" {
			diag = strings.TrimSpace(data.ErrorCode)
		}
		if diag != "" {
			metaRows.WriteString(fmt.Sprintf(
				`<div class="diag-box"><span class="diag-label">%s</span><span class="diag-value">%s</span></div>`,
				html.EscapeString(reasonLabel),
				html.EscapeString(diag),
			))
		}
	}

	var manageAction string
	if u := strings.TrimSpace(data.ManageURL); u != "" {
		manageAction = fmt.Sprintf(
			`<a class="btn-secondary" href="%s" rel="noopener noreferrer">%s</a>`,
			html.EscapeString(u),
			html.EscapeString(manageLabel),
		)
	}

	return fmt.Sprintf(`<!doctype html>
<html lang="%s">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>%s</title>
  <style>
    :root {
      color-scheme: light dark;
      --bg: #f4f7fb;
      --card: rgba(255, 255, 255, 0.94);
      --border: rgba(15, 23, 42, 0.08);
      --shadow: 0 24px 60px -24px rgba(15, 23, 42, 0.14), 0 4px 16px -4px rgba(15, 23, 42, 0.05);
      --subtle: rgba(15, 23, 42, 0.032);
      --hairline: rgba(15, 23, 42, 0.08);
      --ink: #0f172a;
      --ink-2: #334155;
      --muted: #64748b;
      --accent: #0d9488;
      --accent-soft: rgba(13, 148, 136, 0.1);
      --accent-border: rgba(13, 148, 136, 0.28);
      --cta-bg: linear-gradient(135deg, #0d9488 0%%, #0f766e 60%%, #115e59 100%%);
      --cta-ink: #ffffff;
      --cta-shadow: 0 8px 20px -6px rgba(13, 148, 136, 0.42);
      --warn: #b45309;
      --warn-soft: rgba(217, 119, 6, 0.1);
      --warn-border: rgba(217, 119, 6, 0.28);
      --danger: #dc2626;
      --danger-soft: rgba(220, 38, 38, 0.09);
      --danger-border: rgba(220, 38, 38, 0.26);
      --term-bg: #0b1220;
      --term-ink: #e2e8f0;
    }
    @media (prefers-color-scheme: dark) {
      :root {
        --bg: #070b14;
        --card: rgba(15, 23, 40, 0.9);
        --border: rgba(148, 163, 184, 0.14);
        --shadow: 0 28px 72px -20px rgba(0, 0, 0, 0.72), inset 0 1px 0 rgba(255, 255, 255, 0.07);
        --subtle: rgba(255, 255, 255, 0.036);
        --hairline: rgba(148, 163, 184, 0.13);
        --ink: #f1f5f9;
        --ink-2: #cbd5e1;
        --muted: #94a3b8;
        --accent: #2dd4bf;
        --accent-soft: rgba(45, 212, 191, 0.12);
        --accent-border: rgba(45, 212, 191, 0.3);
        --cta-bg: linear-gradient(135deg, #5eead4 0%%, #2dd4bf 55%%, #14b8a6 100%%);
        --cta-ink: #042420;
        --cta-shadow: 0 8px 24px -6px rgba(45, 212, 191, 0.4);
        --warn: #fcd34d;
        --warn-soft: rgba(251, 191, 36, 0.12);
        --warn-border: rgba(251, 191, 36, 0.3);
        --danger: #fca5a5;
        --danger-soft: rgba(248, 113, 113, 0.12);
        --danger-border: rgba(248, 113, 113, 0.3);
        --term-bg: #050912;
        --term-ink: #e2e8f0;
      }
    }
    * { box-sizing: border-box; }
    html, body {
      margin: 0;
      min-height: 100%%;
      font-family: system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif;
      -webkit-font-smoothing: antialiased;
      background-color: var(--bg);
      color: var(--ink);
    }
    .stage {
      position: relative;
      display: flex;
      min-height: 100vh;
      align-items: center;
      justify-content: center;
      padding: 24px 16px;
      overflow: hidden;
    }
    .ambient {
      pointer-events: none;
      position: fixed;
      inset: 0;
      background:
        radial-gradient(ellipse 66%% 48%% at 50%% -6%%, rgba(13, 148, 136, 0.14), transparent 68%%),
        radial-gradient(ellipse 46%% 34%% at 82%% 8%%, rgba(56, 117, 246, 0.08), transparent 64%%);
    }
    .card {
      position: relative;
      z-index: 1;
      width: 100%%;
      max-width: 432px;
      border-radius: 20px;
      border: 1px solid var(--border);
      background: var(--card);
      backdrop-filter: blur(22px) saturate(160%%);
      -webkit-backdrop-filter: blur(22px) saturate(160%%);
      box-shadow: var(--shadow);
      padding: 30px 28px 24px;
      text-align: center;
    }
    .site-header {
      display: inline-flex;
      align-items: center;
      gap: 8px;
      margin-bottom: 22px;
      font-size: 13px;
      font-weight: 600;
      letter-spacing: -0.01em;
      color: var(--muted);
    }
    .site-sep {
      width: 1px;
      height: 11px;
      background: var(--hairline);
    }
    .site-sub {
      font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
      font-size: 11px;
      font-weight: 650;
      letter-spacing: 0.06em;
      color: var(--accent);
    }
    .emblem {
      margin: 0 auto 18px;
      width: 56px;
      height: 56px;
      border-radius: 16px;
      display: flex;
      align-items: center;
      justify-content: center;
    }
    .emblem.is-success {
      background: var(--accent-soft);
      border: 1px solid var(--accent-border);
      color: var(--accent);
      animation: emblem-settle 0.36s cubic-bezier(0.16, 1, 0.3, 1);
    }
    .emblem.is-cancelled {
      background: var(--warn-soft);
      border: 1px solid var(--warn-border);
      color: var(--warn);
    }
    .emblem.is-error {
      background: var(--danger-soft);
      border: 1px solid var(--danger-border);
      color: var(--danger);
    }
    .emblem-svg { width: 26px; height: 26px; display: block; }
    @keyframes emblem-settle {
      from { transform: scale(0.92); }
      to { transform: scale(1); }
    }
    h1 {
      margin: 0;
      font-size: 21px;
      font-weight: 680;
      line-height: 1.3;
      letter-spacing: -0.025em;
      color: var(--ink);
      text-wrap: balance;
    }
    .subtitle {
      margin: 10px auto 0;
      max-width: 36ch;
      font-size: 13.5px;
      line-height: 1.58;
      color: var(--muted);
    }
    .meta-strip {
      margin: 20px 0 0;
      padding: 12px 14px;
      border-radius: 12px;
      border: 1px solid var(--hairline);
      background: var(--subtle);
      display: flex;
      flex-direction: column;
      gap: 8px;
      text-align: left;
    }
    .meta-row {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 12px;
      font-size: 12.5px;
    }
    .meta-row dt { color: var(--muted); flex-shrink: 0; }
    .meta-row dd {
      margin: 0;
      min-width: 0;
      color: var(--ink);
      font-weight: 550;
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
      text-align: right;
    }
    .mono {
      font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
      font-size: 12px;
    }
    .diag-box {
      margin: 18px 0 0;
      padding: 10px 12px;
      border-radius: 11px;
      border: 1px solid var(--hairline);
      background: var(--subtle);
      display: flex;
      align-items: baseline;
      justify-content: space-between;
      gap: 10px;
      font-size: 12px;
      text-align: left;
    }
    .diag-label { color: var(--muted); flex-shrink: 0; }
    .diag-value {
      font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
      color: var(--ink-2);
      word-break: break-word;
      text-align: right;
    }
    .terminal-bar {
      margin-top: 16px;
      padding: 11px 14px;
      border-radius: 12px;
      background: var(--term-bg);
      border: 1px solid rgba(148, 163, 184, 0.16);
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 12px;
    }
    .terminal-state {
      display: inline-flex;
      align-items: center;
      gap: 8px;
      font-size: 12.5px;
      font-weight: 550;
      color: var(--term-ink);
    }
    .state-dot {
      width: 8px;
      height: 8px;
      border-radius: 999px;
      flex-shrink: 0;
    }
    .state-dot.is-ready { background: #10b981; box-shadow: 0 0 8px rgba(16, 185, 129, 0.7); }
    .state-dot.is-idle { background: #f59e0b; }
    .state-dot.is-failed { background: #f87171; }
    .terminal-hint {
      font-size: 11.5px;
      color: #94a3b8;
      white-space: nowrap;
    }
    .actions {
      margin-top: 20px;
      display: flex;
      flex-direction: column;
      gap: 9px;
    }
    .btn-primary {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      width: 100%%;
      height: 44px;
      border: 0;
      border-radius: 12px;
      background: var(--cta-bg);
      color: var(--cta-ink);
      font: inherit;
      font-size: 14px;
      font-weight: 650;
      cursor: pointer;
      box-shadow: var(--cta-shadow);
      transition: transform 0.14s cubic-bezier(0.16, 1, 0.3, 1), opacity 0.15s ease;
    }
    .btn-primary:hover { transform: translateY(-1px); }
    .btn-primary:active { transform: translateY(0); }
    .btn-secondary {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      width: 100%%;
      height: 40px;
      border-radius: 12px;
      border: 1px solid var(--hairline);
      background: transparent;
      color: var(--ink-2);
      font-size: 13px;
      font-weight: 550;
      text-decoration: none;
      transition: background-color 0.15s ease, color 0.15s ease;
    }
    .btn-secondary:hover { background: var(--subtle); color: var(--ink); }
    .btn-primary:focus-visible, .btn-secondary:focus-visible {
      outline: 2px solid var(--accent);
      outline-offset: 2px;
    }
    .close-hint {
      display: none;
      margin: 10px 0 0;
      font-size: 12px;
      color: var(--muted);
    }
    .close-hint.is-visible { display: block; }
    .footer {
      margin: 18px 0 0;
      padding-top: 14px;
      border-top: 1px solid var(--hairline);
      font-size: 11.5px;
      line-height: 1.5;
      color: var(--muted);
      text-wrap: balance;
    }
    @media (max-width: 480px) {
      .card { padding: 26px 20px 20px; border-radius: 18px; }
      h1 { font-size: 19.5px; }
    }
    @media (prefers-reduced-motion: reduce) {
      .emblem.is-success { animation: none; }
      .btn-primary, .btn-secondary { transition: none; }
    }
  </style>
</head>
<body>
  <main class="stage">
    <div class="ambient" aria-hidden="true"></div>
    <section class="card" aria-labelledby="cb-title">
      <div class="site-header">
        <span>%s</span>
        <span class="site-sep" aria-hidden="true"></span>
        <span class="site-sub">CLI</span>
      </div>
      <div class="emblem %s">%s</div>
      <h1 id="cb-title">%s</h1>
      <p class="subtitle">%s</p>
      %s
      <div class="terminal-bar">
        <span class="terminal-state"><span class="state-dot %s" aria-hidden="true"></span><span>%s</span></span>
        <span class="terminal-hint">%s</span>
      </div>
      <div class="actions">
        <button id="close-tab-btn" type="button" class="btn-primary">%s</button>
        %s
      </div>
      <p id="close-hint" class="close-hint" role="status">%s</p>
      <p class="footer">%s</p>
    </section>
  </main>
  <script>
    (function () {
      var btn = document.getElementById('close-tab-btn');
      var hint = document.getElementById('close-hint');
      if (!btn) return;
      btn.addEventListener('click', function () {
        window.close();
        setTimeout(function () {
          if (hint) hint.classList.add('is-visible');
        }, 120);
      });
    })();
  </script>
</body>
</html>`,
		langAttr,
		html.EscapeString(docTitle),
		html.EscapeString(brandName),
		emblemClass,
		emblemSVG,
		html.EscapeString(heading),
		html.EscapeString(subtitle),
		metaRows.String(),
		statusClass,
		html.EscapeString(statusTitle),
		html.EscapeString(statusHint),
		html.EscapeString(closeLabel),
		manageAction,
		html.EscapeString(closeHint),
		html.EscapeString(footerText),
	)
}
