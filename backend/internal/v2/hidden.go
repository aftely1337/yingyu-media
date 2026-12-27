package v2

import "fmt"

// Admin visibility holds live in v2_admin_hidden. An empty ID or !download hides
// the whole work. A valid item ID hides one video item. The
// helpers below build the read-side predicates shared by every browse,
// playback, progress and recommendation query so hidden entries behave like
// unknown ids without deleting any stored row or media file.
func workNotHiddenSQL(workAlias string) string {
	return fmt.Sprintf(`NOT EXISTS (
		SELECT 1 FROM v2_admin_hidden h
		WHERE h.work_id = %s.work_id AND h.item_id IN ('','!download'))`, workAlias)
}

// itemNotHiddenForSQL builds the item hold predicate from explicit SQL
// expressions for the item's work and item ids. itemNotHiddenSQL is the
// alias-based form used by item joins; pre-aggregated count queries reuse this
// exact predicate so counts and item lists cannot drift apart.
func itemNotHiddenForSQL(workIDExpr, itemIDExpr string) string {
	return fmt.Sprintf(`NOT EXISTS (
		SELECT 1 FROM v2_admin_hidden h
		WHERE h.work_id = %s AND h.item_id IN ('','!download',%s))`, workIDExpr, itemIDExpr)
}

func itemNotHiddenSQL(workAlias, itemAlias string) string {
	return itemNotHiddenForSQL(workAlias+".work_id", itemAlias+".item_id")
}

// visibleWorkItemCountSQL returns a scalar subquery counting only the items of
// workAlias that are not covered by a whole-work or item-level hold.
func visibleWorkItemCountSQL(workAlias string) string {
	return fmt.Sprintf(`(SELECT COUNT(*) FROM v2_work_items vi
		WHERE vi.work_id = %s.work_id AND %s)`,
		workAlias, itemNotHiddenForSQL(workAlias+".work_id", "vi.item_id"))
}

// visibleWorkItemBytesSQL returns the matching visible byte total for
// workAlias. It uses the same predicate as visibleWorkItemCountSQL.
func visibleWorkItemBytesSQL(workAlias string) string {
	return fmt.Sprintf(`(SELECT COALESCE(SUM(vi.size_bytes), 0) FROM v2_work_items vi
		WHERE vi.work_id = %s.work_id AND %s)`,
		workAlias, itemNotHiddenForSQL(workAlias+".work_id", "vi.item_id"))
}
