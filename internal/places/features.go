// Package places suggests where a download should go, learned only from
// the folders the user chose before (smart destinations, issue #6).
//
// Every download is reduced to a few opaque keys (the site, the site plus
// the first folder of the link's path, and a coarse file category). A
// choice ties those keys to the folder the user picked. Suggestions are
// counting with recency decay: no AI, no file contents, no names
// interpreted. Every suggestion passes the path policy, so it can only
// point inside the save folders.
package places

import (
	"net/url"
	"path"
	"strings"
)

// Features are the opaque keys of one download.
type Features struct {
	Site     string `json:"site,omitempty"`     // "nexusmods.com"
	PathKey  string `json:"path_key,omitempty"` // "nexusmods.com/skyrimspecialedition"
	Category string `json:"category,omitempty"` // image, video, ... other
}

// SiteTorrent is the site key of every magnet link.
const SiteTorrent = "torrent"

// Categories, coarse on purpose.
const (
	CatImage    = "image"
	CatVideo    = "video"
	CatAudio    = "audio"
	CatDocument = "document"
	CatArchive  = "archive"
	CatModel    = "model"
	CatProgram  = "program"
	CatCode     = "code"
	CatOther    = "other"
)

var extCategory = map[string]string{}

func init() {
	for cat, exts := range map[string]string{
		CatImage:    ".png .jpg .jpeg .jfif .gif .webp .bmp .svg .tif .tiff .heic .avif .ico .psd .raw",
		CatVideo:    ".mp4 .m4v .mkv .webm .mov .avi .wmv .flv .mpg .mpeg .3gp",
		CatAudio:    ".mp3 .flac .wav .ogg .oga .opus .m4a .aac .wma .mka",
		CatDocument: ".pdf .doc .docx .xls .xlsx .ppt .pptx .odt .ods .odp .rtf .txt .md .epub .csv",
		CatArchive:  ".zip .7z .rar .tar .gz .tgz .xz .txz .bz2 .tbz2 .zst .iso .cab",
		CatModel:    ".safetensors .gguf .ckpt .pt .pth .onnx",
		CatProgram:  ".exe .msi .msix .appx .appimage .deb .rpm .dmg .pkg .apk",
		CatCode:     ".py .js .mjs .go .rs .c .cc .cpp .h .hpp .java .kt .rb .php .sh .ps1 .bat .json .yaml .yml .toml .ipynb",
	} {
		for _, e := range strings.Fields(exts) {
			extCategory[e] = cat
		}
	}
}

// kindCategory maps inspect.Type.Kind (detected from the first bytes) to
// a category, for names without a known extension.
var kindCategory = map[string]string{
	"image": CatImage, "video": CatVideo, "audio": CatAudio, "document": CatDocument,
	"text": CatDocument, "html": CatDocument, "archive": CatArchive, "model": CatModel,
	"executable": CatProgram,
}

// Category returns the coarse category of a file from its name, falling
// back to the detected kind (inspect.Type.Kind, may be empty).
func Category(name, kind string) string {
	if c, ok := extCategory[strings.ToLower(path.Ext(name))]; ok {
		return c
	}
	if c, ok := kindCategory[kind]; ok {
		return c
	}
	return CatOther
}

// Site returns the lower-case host without "www." and without a port.
func Site(u *url.URL) string {
	h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return strings.TrimPrefix(h, "www.")
}

// FeaturesOf extracts the keys of a download. name is the file name (if
// empty, the last part of the link's path); kind is the detected type
// (optional). The path key is the site plus the first folder of the path,
// and is left empty for links like site.com/file.zip.
func FeaturesOf(rawURL, name, kind string) (Features, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err == nil && strings.EqualFold(u.Scheme, "magnet") {
		// Torrents (task 08) share one site key, "torrent".
		if name == "" {
			q, _ := url.ParseQuery(strings.TrimPrefix(u.Opaque, "?") + u.RawQuery)
			name = q.Get("dn")
		}
		return Features{Site: SiteTorrent, Category: Category(name, kind)}, true
	}
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return Features{}, false
	}
	f := Features{Site: Site(u)}
	if f.Site == "" {
		return Features{}, false
	}
	var segs []string
	for _, s := range strings.Split(u.Path, "/") {
		if s != "" {
			segs = append(segs, s)
		}
	}
	if len(segs) >= 2 {
		f.PathKey = f.Site + "/" + segs[0]
	}
	if name == "" && len(segs) > 0 {
		name = segs[len(segs)-1]
	}
	f.Category = Category(name, kind)
	return f, true
}

// plural is the category as used in reasons ("you use this for images").
func plural(cat string) string {
	switch cat {
	case CatAudio:
		return "audio"
	case CatCode:
		return "code files"
	case CatOther, "":
		return "files"
	}
	return cat + "s"
}
