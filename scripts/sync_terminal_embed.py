#!/usr/bin/env python3
from __future__ import annotations

from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
XTERM_JS = ROOT / "web/node_modules/@xterm/xterm/lib/xterm.js"
XTERM_CSS = ROOT / "web/node_modules/@xterm/xterm/css/xterm.css"
FIT_JS = ROOT / "web/node_modules/@xterm/addon-fit/lib/addon-fit.js"

TARGETS = [
    ROOT / "apps/apple/Pebble/terminal-embed.html",
    ROOT / "apps/android/app/src/main/assets/terminal-embed.html",
]


def build_html() -> str:
    css = XTERM_CSS.read_text(encoding="utf-8")
    xterm_js = XTERM_JS.read_text(encoding="utf-8").replace("</script>", "<\\/script>")
    fit_js = FIT_JS.read_text(encoding="utf-8").replace("</script>", "<\\/script>")
    return f"""<!doctype html>
<html>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,user-scalable=no">
<style>
{css}
html, body {{
  margin: 0;
  padding: 0;
  width: 100%;
  height: 100%;
  overflow: hidden;
  background: #050505;
}}
#term {{
  width: 100%;
  height: 100%;
  padding: 8px 10px;
  box-sizing: border-box;
}}
.xterm {{ height: 100%; }}
</style>
</head>
<body>
<div id="term"></div>
<script>{xterm_js}</script>
<script>{fit_js}</script>
<script>
(function() {{
  function emit(obj) {{
    try {{
      if (window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.pebbleTerm) {{
        window.webkit.messageHandlers.pebbleTerm.postMessage(obj);
      }} else if (window.PebbleTerm && typeof window.PebbleTerm.postMessage === 'function') {{
        window.PebbleTerm.postMessage(JSON.stringify(obj));
      }}
    }} catch (e) {{}}
  }}

  function decodeBase64(b64) {{
    var bin = atob(b64);
    var arr = new Uint8Array(bin.length);
    for (var i = 0; i < bin.length; i++) arr[i] = bin.charCodeAt(i);
    return arr;
  }}

  var host = document.getElementById('term');
  var term = new Terminal({{
    cursorBlink: true,
    fontFamily: 'ui-monospace, "SF Mono", Menlo, Consolas, monospace',
    fontSize: 13,
    lineHeight: 1.4,
    scrollback: 3000,
    theme: {{
      background: '#050505',
      foreground: '#f3f1ee',
      cursor: '#30d158',
      selectionBackground: '#404040'
    }}
  }});
  var fit = new FitAddon.FitAddon();
  term.loadAddon(fit);
  term.open(host);
  try {{ fit.fit(); }} catch (e) {{}}

  term.onData(function(data) {{
    emit({{ type: 'input', data: data }});
  }});

  function syncSize() {{
    if (!host.clientWidth || !host.clientHeight) return;
    try {{
      fit.fit();
      emit({{ type: 'resize', cols: term.cols, rows: term.rows }});
    }} catch (e) {{}}
  }}

  if (typeof ResizeObserver !== 'undefined') {{
    new ResizeObserver(syncSize).observe(host);
  }} else {{
    window.addEventListener('resize', syncSize);
  }}

  window.__pebbleTerm = {{
    writeBase64: function(b64) {{
      if (!b64) return;
      term.write(decodeBase64(b64));
    }},
    clear: function() {{ term.clear(); }},
    focus: function() {{ term.focus(); }},
    blur: function() {{
      term.blur();
      var ta = term.textarea || host.querySelector('textarea');
      if (ta) {{
        ta.blur();
      }}
      if (document.activeElement && typeof document.activeElement.blur === 'function') {{
        document.activeElement.blur();
      }}
    }},
    setActive: function(active) {{
      var ta = term.textarea || host.querySelector('textarea');
      if (!active) {{
        term.blur();
        if (ta) {{
          ta.blur();
          ta.disabled = true;
        }}
        if (document.activeElement && typeof document.activeElement.blur === 'function') {{
          document.activeElement.blur();
        }}
      }} else if (ta) {{
        ta.disabled = false;
      }}
    }},
    fit: function() {{ syncSize(); }},
    getSelection: function() {{ return term.getSelection() || ''; }},
    setTheme: function(bg, fg, cursor, selection) {{
      document.documentElement.style.background = bg;
      document.body.style.background = bg;
      term.options.theme = {{
        background: bg,
        foreground: fg,
        cursor: cursor,
        selectionBackground: selection
      }};
    }}
  }};

  requestAnimationFrame(syncSize);
  emit({{ type: 'ready', cols: term.cols, rows: term.rows }});
}})();
</script>
</body>
</html>
"""


def main() -> None:
    html = build_html()
    for target in TARGETS:
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(html, encoding="utf-8")
        print(f"wrote {target.relative_to(ROOT)} ({len(html)} bytes)")


if __name__ == "__main__":
    main()
