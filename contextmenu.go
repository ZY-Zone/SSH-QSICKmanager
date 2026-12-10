package main

import (
	"strings"

	"github.com/egoist/mygo"
)

// attachChineseContextMenu turns WebView2's own context menu into a Chinese
// one. MyGo hands the app the web view's native items before they are shown;
// we only change their labels and hide the entries that make no sense in the
// launcher, so every item keeps the behavior WebView2 gave it (copy, paste,
// inspect element, ...).
//
// Must be called right after NewWindow: the listener has to be in place
// before the page navigates, otherwise the first menus still come from
// WebView2 untouched.
func attachChineseContextMenu(page *mygo.Page) {
	if page == nil {
		return
	}
	page.OnContextMenu(func(e *mygo.ContextMenuEvent) {
		if e == nil || e.Menu == nil {
			return
		}
		localizeContextMenu(e.Menu)
	})
}

// contextMenuLabelByID maps MyGo's stable item IDs to Chinese.
var contextMenuLabelByID = map[string]string{
	mygo.ContextMenuReload:               "刷新",
	mygo.ContextMenuInspect:              "检查元素",
	mygo.ContextMenuUndo:                 "撤销",
	mygo.ContextMenuRedo:                 "重做",
	mygo.ContextMenuCut:                  "剪切",
	mygo.ContextMenuCopy:                 "复制",
	mygo.ContextMenuPaste:                "粘贴",
	mygo.ContextMenuPasteAndMatchStyle:   "粘贴为纯文本",
	mygo.ContextMenuDelete:               "删除",
	mygo.ContextMenuSelectAll:            "全选",
	mygo.ContextMenuOpenLink:             "打开链接",
	mygo.ContextMenuOpenLinkInNewWindow:  "在新窗口中打开链接",
	mygo.ContextMenuDownloadLink:         "链接另存为",
	mygo.ContextMenuCopyLink:             "复制链接地址",
	mygo.ContextMenuOpenImageInNewWindow: "在新窗口中打开图片",
	mygo.ContextMenuDownloadImage:        "图片另存为",
	mygo.ContextMenuCopyImage:            "复制图片",
	mygo.ContextMenuCopyImageURL:         "复制图片地址",
	mygo.ContextMenuOpenFrameInNewWindow: "在新窗口中打开框架",
	mygo.ContextMenuOpenMediaInNewWindow: "在新窗口中打开媒体",
	mygo.ContextMenuDownloadMedia:        "媒体另存为",
	mygo.ContextMenuCopyMediaURL:         "复制媒体地址",
	mygo.ContextMenuMediaControls:        "显示/隐藏媒体控件",
	mygo.ContextMenuMediaLoop:            "循环播放",
	mygo.ContextMenuMediaFullScreen:      "全屏",
	mygo.ContextMenuPictureInPicture:     "画中画",
	mygo.ContextMenuLookUp:               "查询",
	mygo.ContextMenuSearchWeb:            "在网页中搜索",
	mygo.ContextMenuPrint:                "打印",
	mygo.ContextMenuShare:                "分享",
	mygo.ContextMenuEmoji:                "表情",
	// WebView2 names these itself; MyGo keeps the platform name as the ID.
	"saveAs":       "另存为",
	"moreTools":    "更多工具",
	"createQrCode": "创建二维码",
}

// contextMenuLabelByText is the fallback for items whose ID is empty or one
// a newer WebView2 introduces: match the English label the platform made.
var contextMenuLabelByText = map[string]string{
	"back":                     "后退",
	"forward":                  "前进",
	"reload":                   "刷新",
	"refresh":                  "刷新",
	"stop":                     "停止",
	"save as":                  "另存为",
	"save page as":             "另存为",
	"print":                    "打印",
	"more tools":               "更多工具",
	"inspect":                  "检查元素",
	"inspect element":          "检查元素",
	"share":                    "分享",
	"create qr code":           "创建二维码",
	"emoji":                    "表情",
	"undo":                     "撤销",
	"redo":                     "重做",
	"cut":                      "剪切",
	"copy":                     "复制",
	"paste":                    "粘贴",
	"paste and match style":    "粘贴为纯文本",
	"paste as plain text":      "粘贴为纯文本",
	"delete":                   "删除",
	"select all":               "全选",
	"open link":                "打开链接",
	"open link in new window":  "在新窗口中打开链接",
	"copy link address":        "复制链接地址",
	"save link as":             "链接另存为",
	"open image in new window": "在新窗口中打开图片",
	"save image as":            "图片另存为",
	"copy image":               "复制图片",
	"copy image address":       "复制图片地址",
	"open frame in new window": "在新窗口中打开框架",
	"open media in new window": "在新窗口中打开媒体",
	"save media as":            "媒体另存为",
	"copy media address":       "复制媒体地址",
	"show all controls":        "显示/隐藏媒体控件",
	"loop":                     "循环播放",
	"full screen":              "全屏",
	"picture in picture":       "画中画",
	"search the web":           "在网页中搜索",
	"look up":                  "查询",
	"translate":                "翻译",
}

// contextMenuDrop removes browser-navigation and sharing entries that do not
// belong in a launcher; the rest of the native menu stays, translated.
var contextMenuDrop = []string{
	mygo.ContextMenuBack,
	mygo.ContextMenuForward,
	mygo.ContextMenuStop,
	mygo.ContextMenuShare,
	mygo.ContextMenuEmoji,
	"createQrCode",
	"spellingGuess",
}

// localizeContextMenu rewrites a menu in place: drop the entries above, then
// translate every remaining item and its submenu.
func localizeContextMenu(menu *mygo.Menu) {
	if menu == nil {
		return
	}
	menu.Remove(contextMenuDrop...)
	localizeContextMenuItems(menu.Items())
}

func localizeContextMenuItems(items []*mygo.MenuItem) {
	for _, item := range items {
		if item == nil {
			continue
		}
		if label, ok := contextMenuLabelByID[item.ID]; ok {
			item.SetLabel(label)
		} else if label, ok := contextMenuLabelByText[normalizeMenuLabel(item.Label)]; ok {
			item.SetLabel(label)
		}
		if len(item.Submenu) > 0 {
			localizeContextMenuItems(item.Submenu)
		}
	}
}

// normalizeMenuLabel makes a platform label comparable: WebView2 may add the
// accelerator after a tab and an ampersand before a mnemonic.
func normalizeMenuLabel(label string) string {
	if i := strings.IndexByte(label, '\t'); i >= 0 {
		label = label[:i]
	}
	label = strings.ReplaceAll(label, "&&", "\x00")
	label = strings.ReplaceAll(label, "&", "")
	label = strings.ReplaceAll(label, "\x00", "&")
	label = strings.TrimSuffix(label, "...")
	label = strings.TrimSuffix(label, "…")
	label = strings.ReplaceAll(label, "…", "")
	return strings.ToLower(strings.TrimSpace(label))
}
