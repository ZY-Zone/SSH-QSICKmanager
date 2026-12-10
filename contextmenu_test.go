package main

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestLocalizeContextMenuTranslatesAndDrops(t *testing.T) {
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{ID: mygo.ContextMenuBack, Label: "Back"},
		{ID: mygo.ContextMenuReload, Label: "Reload"},
		{ID: mygo.ContextMenuCopy, Label: "Copy"},
		{ID: "moreTools", Label: "More tools", Submenu: []*mygo.MenuItem{
			{ID: mygo.ContextMenuInspect, Label: "Inspect"},
			{ID: "", Label: "Print"},
		}},
		mygo.Separator(),
	})

	localizeContextMenu(menu)

	if item := menu.ItemByID(mygo.ContextMenuBack); item != nil {
		t.Fatalf("Back should be removed, got %#v", item)
	}
	if got := menu.ItemByID(mygo.ContextMenuReload); got == nil || got.Label != "刷新" {
		t.Fatalf("Reload label = %#v, want 刷新", got)
	}
	if got := menu.ItemByID(mygo.ContextMenuCopy); got == nil || got.Label != "复制" {
		t.Fatalf("Copy label = %#v, want 复制", got)
	}
	if got := menu.ItemByID("moreTools"); got == nil || got.Label != "更多工具" {
		t.Fatalf("More tools label = %#v, want 更多工具", got)
	}
	if got := menu.ItemByID(mygo.ContextMenuInspect); got == nil || got.Label != "检查元素" {
		t.Fatalf("Inspect label = %#v, want 检查元素", got)
	}
}

func TestLocalizeContextMenuFallsBackToEnglishLabel(t *testing.T) {
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{ID: "someFutureWebView2Item", Label: "Save as…"},
		{ID: "anotherFutureItem", Label: "&Copy\tCtrl+C"},
	})

	localizeContextMenu(menu)

	if got := menu.Items()[0].Label; got != "另存为" {
		t.Fatalf("Save as label = %q, want 另存为", got)
	}
	if got := menu.Items()[1].Label; got != "复制" {
		t.Fatalf("Copy label = %q, want 复制", got)
	}
}

func TestNormalizeMenuLabel(t *testing.T) {
	cases := map[string]string{
		"&Copy\tCtrl+C": "copy",
		"Save as…":      "save as",
		"&&File":        "&file",
		"  Inspect  ":   "inspect",
	}
	for in, want := range cases {
		if got := normalizeMenuLabel(in); got != want {
			t.Errorf("normalizeMenuLabel(%q) = %q, want %q", in, got, want)
		}
	}
}
