package rcfrontend

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestFrontend1525AssetProvenance pins the verbatim extracted upstream assets.
func TestFrontend1525AssetProvenance(t *testing.T) {
	for name, digest := range map[string]string{
		"main.js":               "c1adeae5c4ae716f50be7cbf30c8c4df6d4c40bfb67d8c230bcbaa5a9bbaa0a6",
		"compiled_tailwind.css": "f47f4273638369b1538f968a10bb3c72c863a24655c0c520248eac985d29905e",
		"audio_processor.js":    "508b0f1c6fd365d0b3139544338f4215c46beccd279098d680997f00d636c655",
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := fs.ReadFile(FS(), name)
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != digest {
				t.Fatalf("embedded %s sha256 = %s, want extracted agy 1.5.25 %s", name, got, digest)
			}
		})
	}
}

// TestFrontendPixelBotSourceAndBindings checks source shipped to browsers, not feature availability.
func TestFrontendPixelBotSourceAndBindings(t *testing.T) {
	for _, touch := range []bool{false, true} {
		t.Run(fmt.Sprintf("touch=%t", touch), func(t *testing.T) {
			rr := httptest.NewRecorder()
			Handler(Options{EnableTouchPatches: touch}).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/main.js", nil))
			if rr.Code != http.StatusOK {
				t.Fatalf("GET /main.js = %d", rr.Code)
			}
			body := rr.Body.String()
			for _, marker := range []string{
				"a=`pixelbot:${String((Math.trunc(b)%a+a)%a+1).padStart(3,\"0\")}`",
				`"data-avatar-mode":"svg","data-bot-id":b.id,"data-bot-name":b.name,"data-bot-glow":c,"data-bot-working":f?"true":"false","data-bot-emote":x`,
				`viewBox:"0 0 16 16",shapeRendering:"crispEdges"`,
				`k.map((Q,R)=>F.createElement("path",{key:R,d:Q.d,fill:Q.color}))`,
				`n&&v?x=f?"working_hover":uEc(b.index):n&&g!==void 0?x=g:f&&(x="working")`,
				`C.current?.closest(".no-animations")==null`,
				`sessionAgents:void 0`,
				`sessionSidebarAgents:b.sessionAgents&&V.listRemoteAgents?b.sessionAgents.createSidebarAgentsConfig`,
			} {
				if !strings.Contains(body, marker) {
					t.Errorf("served bundle missing upstream PixelBot/binding source %q", marker)
				}
			}
			if got := strings.Count(body, `sessionAgents:void 0`); got != 1 {
				t.Errorf("default absent sessionAgents binding count = %d, want 1", got)
			}
		})
	}
}

// TestFrontendPixelBotDecode executes only pure upstream helpers from the HTTP-served bundle.
func TestFrontendPixelBotDecode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node is required for executable PixelBot parity regression")
	}
	const script = `
const assert = require("node:assert/strict");
const vm = require("node:vm");
const source = require("node:fs").readFileSync(0, "utf8");
function slice(start, end) {
 const from = source.indexOf(start);
 assert.notEqual(from, -1, "missing helper start: " + start);
 const to = source.indexOf(end, from);
 assert.ok(to > from, "missing helper end: " + end);
 return source.slice(from, to);
}
// No application initialization, React hooks, network, or feature binding code is evaluated.
const pure = slice("function YBa(", "function $q(") + ";var " +
 slice('FEc="', "var PEc=");
const context = vm.createContext({assert});
vm.runInContext(pure + "\n" + String.raw` + "`" + `
 assert.equal(xW.length, 200);
 assert.equal(new Set(xW.map(bot => bot.id)).size, 200);
 assert.equal(LEc("ignored", "pixelbot:001").name, "Mota");
 assert.equal(LEc("ignored", "pixelbot:200").name, "Oxbit");
 assert.equal(LEc("ignored", "  pixelbot:mOtA  ").id, "pixelbot:001");
 // Bare names are not explicit overrides in this upstream build.
 assert.equal(LEc("parity-agent", "Mota").id, "pixelbot:169");
 assert.equal(YBa("parity-agent"), 4219772168);
 assert.equal(LEc("parity-agent").id, "pixelbot:169");
 for (const icon of [undefined, "unknown", "pixelbot:000", "pixelbot:201"]) {
  assert.equal(LEc("parity-agent", icon).id, "pixelbot:169");
 }
 assert.equal(LEc("").id, LEc("agent").id);
 assert.equal(MEc("BLUE", "aurora"), "ice");
 assert.equal(MEc("invalid", "ember"), "ember");
 assert.equal(JEc("3a2."), "aaa..");
 assert.equal(IEc("0001").join(","), "#0D0C14,#7A8099");
 const first = OEc(0);
 assert.equal(first.length, 6);
 assert.equal(first[1].color, "#7A8099");
 assert.equal(first[1].d, "M8 0h1v1h-1zM7 1h1v1h-1zM8 2h1v1h-1z");
 assert.equal(OEc(200), first);
 assert.equal(OEc(-1), OEc(199));
 // Validate every generated SVG path command fits the 16-by-16 sprite viewBox.
 for (let i = 0; i < 200; i++) {
  const paths = OEc(i);
  assert.ok(paths.length > 0);
  for (const path of paths) {
   assert.match(path.color, /^#[0-9A-F]{6}$/);
   const runs = [...path.d.matchAll(/M(\d+) (\d+)h(\d+)v1h-(\d+)z/g)];
   assert.ok(runs.length > 0);
   assert.equal(runs.map(run => run[0]).join(""), path.d);
   for (const [, x, y, width, back] of runs) {
    assert.equal(width, back);
    assert.ok(+width > 0 && +x + +width <= 16 && +y < 16);
   }
  }
 }
` + "`" + `, context, {timeout: 2000});
console.log("PixelBot: 200 sprites, selection/fallback, palette and SVG paths passed");
`
	body := servedMainJS(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "-e", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdin = strings.NewReader(body)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PixelBot Node regression: %v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}
