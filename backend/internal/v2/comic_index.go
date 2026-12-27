package v2

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const (
	ComicEvidenceSingleVolume = "single_volume"
	ComicEvidenceChapterDirs  = "chapter_directories"
)

type comicIndexItem struct {
	ItemID   string
	ItemKey  string
	FileName string
}

type comicChapterPlan struct {
	Key      string
	Title    string
	Evidence string
	Items    []comicIndexItem
}

type comicPlan struct {
	Evidence     string
	EvidenceNote string
	Chapters     []comicChapterPlan
}

var (
	// Only explicit chapter markers count as reliable boundaries. A flat
	// directory, a mixed layout, or arbitrary folder names stay one volume.
	chapterCNPattern         = regexp.MustCompile(`^第\s*[0-9零〇一二两三四五六七八九十百千万]+\s*[话話回卷集部篇册冊幕章]`)
	chapterLatinPattern      = regexp.MustCompile(`(?i)^(?:chapter|chap|ch|volume|vol|episode|ep|part)\s*[._-]?\s*\d+(?:$|[^a-z0-9])`)
	chapterLatinSpecial      = regexp.MustCompile(`(?i)^(?:prologue|epilogue|extra|special|bonus)(?:$|[^a-z])`)
	chapterChineseSpecial    = regexp.MustCompile(`^(?:序章|终章|番外|后记|後記|附录|附錄)(?:$|[\s_\-.:：·、]|\d|篇|章|话|回|卷|集)`)
)

func isExplicitChapterDir(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	return chapterCNPattern.MatchString(name) ||
		chapterLatinPattern.MatchString(name) ||
		chapterLatinSpecial.MatchString(name) ||
		chapterChineseSpecial.MatchString(name)
}

// naturalCompare orders digit runs numerically and everything else
// case-insensitively, so 2.jpg sorts before 10.jpg without ever splitting a
// flat comic into invented chapters.
func naturalCompare(a, b string) int {
	a = strings.ToLower(a)
	b = strings.ToLower(b)
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		ca, cb := a[ia], b[ib]
		if ca >= '0' && ca <= '9' && cb >= '0' && cb <= '9' {
			ja := ia
			for ja < len(a) && a[ja] >= '0' && a[ja] <= '9' {
				ja++
			}
			jb := ib
			for jb < len(b) && b[jb] >= '0' && b[jb] <= '9' {
				jb++
			}
			na := strings.TrimLeft(a[ia:ja], "0")
			nb := strings.TrimLeft(b[ib:jb], "0")
			if len(na) != len(nb) {
				if len(na) < len(nb) {
					return -1
				}
				return 1
			}
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
			if ja-ia != jb-ib {
				if ja-ia < jb-ib {
					return -1
				}
				return 1
			}
			ia, ib = ja, jb
			continue
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
		ia++
		ib++
	}
	if ia < len(a) {
		return 1
	}
	if ib < len(b) {
		return -1
	}
	return 0
}

func sortComicItems(items []comicIndexItem) {
	primary := func(item comicIndexItem) string {
		if strings.TrimSpace(item.ItemKey) != "" {
			return item.ItemKey
		}
		return item.FileName
	}
	sort.SliceStable(items, func(i, j int) bool {
		if cmp := naturalCompare(primary(items[i]), primary(items[j])); cmp != 0 {
			return cmp < 0
		}
		return items[i].ItemID < items[j].ItemID
	})
}

// planComicChapters derives chapters strictly from explicit directory
// evidence. Every image must sit in a chapter-marked directory; otherwise the
// whole work is one naturally sorted volume. Page counts never create
// chapters.
func planComicChapters(items []comicIndexItem) comicPlan {
	byDir := make(map[string][]comicIndexItem)
	hasFlat := false
	for _, item := range items {
		key := strings.ReplaceAll(strings.TrimSpace(item.ItemKey), "\\", "/")
		key = strings.TrimPrefix(key, "./")
		if key == "" {
			key = strings.TrimSpace(item.FileName)
		}
		dir, _, nested := strings.Cut(key, "/")
		if !nested || dir == "" || dir == "." {
			hasFlat = true
			break
		}
		byDir[dir] = append(byDir[dir], item)
	}
	if hasFlat || len(byDir) == 0 {
		ordered := append([]comicIndexItem(nil), items...)
		sortComicItems(ordered)
		return comicPlan{
			Evidence:     ComicEvidenceSingleVolume,
			EvidenceNote: "未发现可靠的章节目录边界，按单卷与文件名自然顺序阅读",
			Chapters: []comicChapterPlan{{
				Key:      "single",
				Title:    "全一卷",
				Evidence: ComicEvidenceSingleVolume,
				Items:    ordered,
			}},
		}
	}
	dirs := make([]string, 0, len(byDir))
	for dir := range byDir {
		if !isExplicitChapterDir(dir) {
			dirs = nil
			break
		}
		dirs = append(dirs, dir)
	}
	if len(dirs) == 0 {
		ordered := append([]comicIndexItem(nil), items...)
		sortComicItems(ordered)
		return comicPlan{
			Evidence:     ComicEvidenceSingleVolume,
			EvidenceNote: "未发现可靠的章节目录边界，按单卷与文件名自然顺序阅读",
			Chapters: []comicChapterPlan{{
				Key:      "single",
				Title:    "全一卷",
				Evidence: ComicEvidenceSingleVolume,
				Items:    ordered,
			}},
		}
	}
	sort.Slice(dirs, func(i, j int) bool {
		if cmp := naturalCompare(dirs[i], dirs[j]); cmp != 0 {
			return cmp < 0
		}
		return dirs[i] < dirs[j]
	})
	chapters := make([]comicChapterPlan, 0, len(dirs))
	for _, dir := range dirs {
		ordered := append([]comicIndexItem(nil), byDir[dir]...)
		sortComicItems(ordered)
		chapters = append(chapters, comicChapterPlan{
			Key:      "dir:" + dir,
			Title:    dir,
			Evidence: ComicEvidenceChapterDirs,
			Items:    ordered,
		})
	}
	return comicPlan{
		Evidence:     ComicEvidenceChapterDirs,
		EvidenceNote: fmt.Sprintf("按目录中的明确章节标记分章，共 %d 章", len(chapters)),
		Chapters:     chapters,
	}
}

func comicEvidenceNote(evidence string, chapterCount, totalPages int) string {
	if totalPages == 0 {
		return "该作品暂无可阅读的图片页"
	}
	switch evidence {
	case ComicEvidenceChapterDirs:
		return fmt.Sprintf("按目录中的明确章节标记分章，共 %d 章", chapterCount)
	default:
		return "未发现可靠的章节目录边界，按单卷与文件名自然顺序阅读"
	}
}

// rebuildComicIndex regenerates the chapter/page index inside the import
// transaction. It reads only rows already inserted for eligible comic works,
// so hidden or excluded records can never enter the reader index.
func rebuildComicIndex(ctx context.Context, tx *sql.Tx) error {
	return indexComicWorks(ctx, tx, "")
}

func indexComicWorks(ctx context.Context, tx *sql.Tx, work string) error {
	query := `
SELECT w.work_id, wi.item_id, wi.item_key, wi.file_name
FROM v2_works w
JOIN v2_work_items wi ON wi.work_id = w.work_id AND wi.media_type = 'image'
WHERE w.kind = 'work' AND w.category = 'comic'`
	var args []any
	if work != "" {
		query += ` AND w.work_id = ?`
		args = append(args, work)
	}
	rows, err := tx.QueryContext(ctx, query+` ORDER BY w.work_id ASC, wi.ordinal ASC, wi.item_id ASC`, args...)
	if err != nil {
		return fmt.Errorf("query comic items for index: %w", err)
	}
	byWork := make(map[string][]comicIndexItem)
	workOrder := make([]string, 0)
	for rows.Next() {
		var workID string
		var item comicIndexItem
		if err := rows.Scan(&workID, &item.ItemID, &item.ItemKey, &item.FileName); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan comic item for index: %w", err)
		}
		if _, ok := byWork[workID]; !ok {
			workOrder = append(workOrder, workID)
		}
		byWork[workID] = append(byWork[workID], item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	sort.Strings(workOrder)

	insertChapter, err := tx.PrepareContext(ctx, `
INSERT INTO v2_comic_chapters (chapter_id, work_id, chapter_index, title, page_count, start_page, evidence)
VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare comic chapter insert: %w", err)
	}
	defer insertChapter.Close()
	insertPage, err := tx.PrepareContext(ctx, `
INSERT INTO v2_comic_pages (page_id, work_id, chapter_id, page_index, global_index)
VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare comic page insert: %w", err)
	}
	defer insertPage.Close()

	for _, workID := range workOrder {
		plan := planComicChapters(byWork[workID])
		global := 0
		for chapterIndex, chapter := range plan.Chapters {
			chapterID, err := ChapterID(workID, chapter.Key)
			if err != nil {
				return fmt.Errorf("comic chapter id for %s: %w", workID, err)
			}
			if _, err := insertChapter.ExecContext(ctx,
				chapterID, workID, chapterIndex, chapter.Title, len(chapter.Items), global, chapter.Evidence,
			); err != nil {
				return fmt.Errorf("insert comic chapter %s: %w", chapterID, err)
			}
			for pageIndex, item := range chapter.Items {
				if _, err := insertPage.ExecContext(ctx,
					item.ItemID, workID, chapterID, pageIndex, global,
				); err != nil {
					return fmt.Errorf("insert comic page %s: %w", item.ItemID, err)
				}
				global++
			}
		}
	}
	return nil
}
