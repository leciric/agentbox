package cli

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"html"
	"image"
	_ "image/gif" // decoders for the gallery's pictures
	"image/jpeg"
	_ "image/png"
	"strings"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// The gallery's pictures are inlined: GitHub's own HTML artifact recipe
// (github/pr-artifacts-getting-started, visual-diff) embeds its screenshots as
// data URIs and refuses more than 4 MiB of them, recommending 1.5 MiB, so the
// sandbox is taken not to load images from elsewhere. Each is scaled down to
// galleryWidth and sent as JPEG.
const (
	galleryBudget = 4 << 20
	galleryWidth  = 1280
)

// thumbURI is the picture as a small JPEG data URI, or "" if it can't be
// read.
func thumbURI(data []byte) string {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return ""
	}
	bnd := src.Bounds()
	w, h := bnd.Dx(), bnd.Dy()
	if w == 0 || h == 0 {
		return ""
	}
	if w > galleryWidth {
		w, h = galleryWidth, h*galleryWidth/w
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, bnd, xdraw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 72}); err != nil {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// renderGallery is the embedded_html artifact: every pair as a before/after
// slider, then every screenshot in a grid. It is one self-contained page: no
// script or style from elsewhere, pictures inlined. The slider works without
// script too (the before is a resizable pane over the after); a script, where
// the sandbox runs one, adds a range input. It returns how many pictures
// were left out to stay in the budget.
func renderGallery(d proofDoc, groups []*prGroup) (string, int) {
	var b strings.Builder
	left := galleryBudget
	skipped := 0
	uris := map[*prItem]string{}
	uri := func(it *prItem) string {
		if u, ok := uris[it]; ok {
			return u
		}
		u := ""
		if it.isImage() && len(it.Data) > 0 {
			u = thumbURI(it.Data)
			if len(u) > left {
				u = ""
				skipped++
			} else {
				left -= len(u)
			}
		}
		uris[it] = u
		return u
	}
	esc := html.EscapeString
	b.WriteString(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>` + esc(orDefault(d.T.Title, "Proof")) + ` · gallery</title>
<style>
:root{color-scheme:light dark;--fg:#1f2328;--muted:#59636e;--line:#d1d9e0;--bg:#fff;--card:#f6f8fa;--accent:#0969da}
@media (prefers-color-scheme:dark){:root{--fg:#f0f6fc;--muted:#9198a1;--line:#3d444d;--bg:#0d1117;--card:#151b23;--accent:#4493f8}}
*{box-sizing:border-box}body{margin:0;padding:24px 16px;font:14px/1.5 -apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif;color:var(--fg);background:var(--bg)}
main{max-width:1100px;margin:0 auto}h1{font-size:22px;margin:0 0 4px}h2{font-size:17px;margin:32px 0 12px;padding-bottom:6px;border-bottom:1px solid var(--line)}
.sub{color:var(--muted);margin:0 0 8px}figure{margin:0}figcaption{margin-top:6px}figcaption small{display:block;color:var(--muted)}
.cmp{position:relative;border:1px solid var(--line);border-radius:6px;overflow:hidden;background:var(--card);line-height:0}
.cmp img{display:block;width:100%;height:auto}
.cmp .before{position:absolute;inset:0 auto 0 0;width:50%;overflow:hidden;resize:horizontal;min-width:8px;max-width:100%;border-right:2px solid var(--accent)}
.cmp .before img{width:auto;height:100%;max-width:none}
.tag{position:absolute;top:8px;padding:0 8px;border-radius:10px;font-size:12px;line-height:20px;background:rgba(0,0,0,.6);color:#fff}
.tag.b{left:8px}.tag.a{right:8px}
input[type=range]{width:100%;margin:8px 0 0}
.pair{margin-bottom:28px}.caps{display:grid;grid-template-columns:1fr 1fr;gap:12px}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(240px,1fr));gap:16px}
.grid img{width:100%;height:auto;border:1px solid var(--line);border-radius:6px;background:var(--card)}
.note{color:var(--muted)}
</style></head><body><main>
`)
	fmt.Fprintf(&b, "<h1>%s</h1>\n", esc(orDefault(d.T.Title, "Proof")))
	if d.Summary != "" {
		fmt.Fprintf(&b, "<p class=\"sub\">%s</p>\n", esc(d.Summary))
	}
	if d.T.Head != "" {
		fmt.Fprintf(&b, "<p class=\"sub\">Commit <code>%s</code>. Drag the line, or the slider under each picture, to compare.</p>\n", esc(d.T.Head[:min(7, len(d.T.Head))]))
	}
	n := 0
	for _, g := range groups {
		pairs, rest := g.layout()
		var shots []*prItem
		for _, it := range rest {
			if it.isImage() && it.Err == nil {
				shots = append(shots, it)
			}
		}
		var slid []prPair
		for _, p := range pairs {
			if p.Before.isImage() && p.After.isImage() {
				slid = append(slid, p)
			}
		}
		if len(slid) == 0 && len(shots) == 0 {
			continue
		}
		fmt.Fprintf(&b, "<h2>%s</h2>\n", esc(g.Title))
		for _, p := range slid {
			bu, au := uri(p.Before), uri(p.After)
			if bu == "" || au == "" {
				continue
			}
			n++
			fmt.Fprintf(&b, `<figure class="pair"><div class="cmp" id="c%d"><img src="%s" alt="%s"><div class="before"><img src="%s" alt="%s"></div><span class="tag b">Before</span><span class="tag a">After</span></div>
<input type="range" min="0" max="100" value="50" aria-label="Before and after: %s" data-for="c%d" hidden>
<figcaption class="caps"><span>%s<small>%s</small></span><span>%s<small>%s</small></span></figcaption></figure>
`, n, au, esc(p.After.Caption), bu, esc(p.Before.Caption), esc(words(p.Name)), n,
				esc(p.Before.Caption), esc(p.Before.madeText()), esc(p.After.Caption), esc(p.After.madeText()))
		}
		if len(shots) > 0 {
			b.WriteString(`<div class="grid">`)
			for _, it := range shots {
				u := uri(it)
				if u == "" {
					continue
				}
				fmt.Fprintf(&b, `<figure><img src="%s" alt="%s" loading="lazy"><figcaption>%s<small>%s</small></figcaption></figure>`, u, esc(it.Caption), esc(it.Caption), esc(it.madeText()))
			}
			b.WriteString("</div>\n")
		}
	}
	if skipped > 0 {
		fmt.Fprintf(&b, "<p class=\"note\">%d more picture(s) left out to keep this page under %d MiB: they are in the group artifacts.</p>\n", skipped, galleryBudget>>20)
	}
	b.WriteString(`</main>
<script>
// Where the sandbox runs scripts, a range input moves the line; without them
// the before pane is resized by its corner.
document.querySelectorAll('input[data-for]').forEach(function (r) {
  var pane = document.getElementById(r.dataset.for).querySelector('.before');
  var fit = function () { pane.querySelector('img').style.width = pane.parentNode.clientWidth + 'px'; };
  r.hidden = false; pane.style.resize = 'none'; fit(); window.addEventListener('resize', fit);
  r.addEventListener('input', function () { pane.style.width = r.value + '%'; });
});
</script>
</body></html>
`)
	return b.String(), skipped
}
