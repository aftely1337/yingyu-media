package v2

import "context"

func (s *Store) ResetShortsFeedback(ctx context.Context, uid int64) error {
	db, err := s.requireFavoritesDB()
	if err != nil {
		return err
	}
	_, err = execUserWrite(ctx, db, uid, "DELETE FROM v2_shorts_feedback WHERE user_id=?", uid)
	return err
}

func (s *Store) RecordShortsFeedback(ctx context.Context, uid int64, ref ShortsVideoRef, action string) error {
	completion, less := 0, 0
	switch action {
	case "seen":
		completion = 1
	case "complete":
		completion = 2
	case "less":
		less = 1
	default:
		return ErrInvalidParam
	}
	db, err := s.requireFavoritesDB()
	if err != nil {
		return err
	}
	result, err := execUserWrite(ctx, db, uid, `INSERT INTO v2_shorts_feedback(user_id,work_id,item_id,completion,less)
 SELECT ?,wi.work_id,wi.item_id,?,? FROM v2_work_items wi JOIN v2_works w ON w.work_id=wi.work_id
 WHERE wi.work_id=? AND wi.item_id=? AND wi.media_type='video' AND w.kind='work' AND `+itemNotHiddenSQL("w", "wi")+`
 ON CONFLICT(user_id,work_id,item_id) DO UPDATE SET
 completion=max(completion,excluded.completion), less=max(less,excluded.less)`, uid, completion, less, ref.WorkID, ref.ItemID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrInvalidParam
	}
	return err
}
