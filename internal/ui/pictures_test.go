package ui

import (
	"bytes"
	"strings"
	"testing"
)

// mark is a small png, the kind an extension draws beside a name.
const mark = "iVBORw0KGgoAAAANSUhEUgAAAEAAAABACAMAAACdt4HsAAACGVBMVEUAAADToHzUoYDTnnvVoX7VoYDUon/UoH3Uon/bkm3Uon/UooDMmWbUooDUooDfn4DVo37Vo4DUooDVooDVooDUon/XoXnUon/Uon/XoYDUon7VooDVooDUon/TonzVoX/VooDTo4DVo4DVqoDUon/UooCqqlX//wDUon/To4DUooDVon7Ton/Vo4DZpoDUooDVooDRonzUon/Uon/Yp4DUo3/VoX/Von7To36/v4DUoX/UooDUon/VooD/gIDUooDUon/Wo4DTon7VpH7Ton7VoX7Ton/Uon/VqoDUooDVooDVn4DUooDVooDRpIDVon/ToYDUon/RooDUooDWpXvToYDVn4DVon7To37Vo37UooDUon/UooDVooDUon/Uon/To37WoIDWooDVooDSpXjTpnrVo3/Ton/VnIDUo4DUoX7TooDToX7To4DTon/UooDWpIDTooDWoYDUooDVon/ToX/Uon/Pn4DToX7VoYDVo37TooDTo4DUooDVooDSoH3Son3To4DTooDUon/YnXbTo37UooDTo4DSoX3Uon/TooDMqnfUon/VooDMmYDVooDUoYDUo4DVooDSpYDUooDGqnHUon/Uon/UpH3VpIDVooDTooDUooDUo3/ToYDUon/Uon/Uon7UooDVo4DUo4DUooDVoYDUon/Uon/UooDWpXzUoX/VoX3Uo3/Uon7UooDVooDVoYDUon/brdvCAAAAsnRSTlMAI4gdSZCDO48H6+YF1OwIW05wWsCzE/e/Jv78HqUpi35Aigbp4gMB2VZ2VbuuFPi6If37GquFeUUE5bjF3gLc51BjQ3tPte0M8qgY+rQckZ75FrAfgDBzS3/gy9bY4eNpPkr2ERejrxK2QW5RetN8OIZEqp2pwxB1VGFodM7qMz+YpPMNb8g6OZ+SD/XwCsZqXmAiwgnv0TUqljSajS6Z8WVYZmTKNr3J0CWbMZVxlHhyBSGxowAAArpJREFUWMPtl9dD1EAQxsOB5RBEsKBUQeTAcmfFhqgogqKCDQvYEAuKothRVBR7Aexdwd4xf6GeN/PtJptN7kHf7nvK/mbmu00y2d0zjJhi+i+K80HxhBJA4qIwGGRCgwkNARnqXe9PFAbDkggmMxme4mkwwpSUSjANZKSnwSjZYDTBMelMxnrVj8uQDTKzCGcD5XgY5JoWjSecB5LvXj+hwGowsTDCA0VMEv2uBsWmTQkUmAQy2dVgit1gKgWCISbT3Oqnz7AbzJxFodlMMty6sYSzhNEcCs0FKdHXz5vPSQtK+WphGT3GRUwWJ2kNluBXistxuZSCy0AqtAbLOaXSX7WCr1dSsHoVk9W6+jWZnFJjGLV8vXYdhdfjAW3QGGzEJOvkT3gThTeDbHGuL9vKCfXhYQOPtgUovp3JjkJHA/ELO629t0uZYaOjAe5xd1N4uAcPba/yjPY51VfbC2CYvp9SmpX+lCXe84EISAU4SCktIIfUetFp3HuiLw8rnco5kkSvtzLyAR0hchSkTTE4hjbJUpe348rXesJeL773ZgFP4r2csq8X6E/WaUzujIDtgGeVFeuc7RFizQs1tkEVePEdvGaeZ1IUsBjkmR66oKzaFy0G2V4GncqDvSTXi51Hp8td9p0rFJQM0kxPlSt75xXJINnb4CqlplQyaRD118woVEfJNSDXYXAjGoOblJwDUsv1t25HY3DnLqV3K/3ZIxa7JkX5CPZS+j2QHiIdOA7Eq5/5fbz4B0QePmLyOAKeKAcSzZHlKZFnIM//jl9g3OJk0IvwSyKvQF6Hh1VveFjguOmJGeOIVm/pzz745TrvF51I6CfyFuTdn9F75R5t+oCEj0TExvlJvqFu3Z75GWeLL0S+ouib8d0yHUf9QIpPmdRPYwAH6S6dQRApvxi1MhmI/TuJ6Z/oNzrxt5kju+4yAAAAAElFTkSuQmCC"

// TestAnExtensionPlacesAPictureInItsText hands the terminal a picture once, draws the cells that stand for it in
// the colour the terminal reads its id from, and hands it over again when the terminal was resized.
func TestAnExtensionPlacesAPictureInItsText(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "1")
	a := pluginFixture(t, `
wraith.commands.create("draw", function()
  local picture = wraith.images.create({ data = "`+mark+`", columns = 2 })
  local again = wraith.images.create({ data = "`+mark+`", columns = 2 })
  assert(picture.id == again.id, "the same picture was kept twice")
  wraith.regions.create({ slot = "footer", lines = { picture.text .. " claude" }, spans = {
    { start = { line = 0, column = 0 }, ["end"] = { line = 0, column = 6 }, style = { foreground = picture.foreground } },
  } })
end)
`)
	sent := &bytes.Buffer{}
	a.pictures = sent
	applyPluginEvents(t, a, a.runCommand("draw"))
	a.sendPictures()
	a.sendPictures()
	want := "\x1b_Gq=2,f=100,a=T,U=1,i=5704193,c=2,r=1,m=0;" + mark + "\x1b\\"
	if sent.String() != want {
		t.Fatalf("the terminal was not handed the picture once, whole and without asking for a reply: %q · %q", sent.String(), a.notice)
	}
	cells := "\U0010EEEE̅̅\U0010EEEE̅̍"
	if screen := a.View(); !strings.Contains(screen, "38;2;87;10;1;48;2;16;20;25m"+cells) || !strings.Contains(screen, " claude") {
		t.Fatalf("the cells of the picture are not drawn in the colour that names it:\n%q", screen)
	}
	a.picturesSent = nil
	if a.sendPictures(); sent.String() != want+want {
		t.Fatal("a cleared terminal was not handed the picture again")
	}
}

// TestATerminalWithoutPicturesGetsNone answers nothing where pictures are not drawn, so the extension draws a glyph.
func TestATerminalWithoutPicturesGetsNone(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "0")
	a := pluginFixture(t, `
wraith.commands.create("draw", function()
  wraith.notify(tostring(wraith.images.create({ data = "`+mark+`", columns = 2 })))
end)
wraith.commands.create("broken", function()
  wraith.notify(tostring(pcall(wraith.images.create, { data = "bm90IGEgcG5n", columns = 2 })))
end)
`)
	sent := &bytes.Buffer{}
	a.pictures = sent
	applyPluginEvents(t, a, a.runCommand("draw"))
	if a.sendPictures(); a.notice != "nil" || sent.Len() != 0 {
		t.Fatalf("a terminal that draws no pictures was handed one: %q %q", a.notice, sent.String())
	}
	t.Setenv("WRAITH_IMAGES", "1")
	applyPluginEvents(t, a, a.runCommand("broken"))
	if a.sendPictures(); !strings.HasPrefix(a.notice, "false") || sent.Len() != 0 {
		t.Fatalf("text that is no png was taken for a picture: %q", a.notice)
	}
}
