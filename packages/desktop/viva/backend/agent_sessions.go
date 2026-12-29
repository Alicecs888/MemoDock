package backend

import (
	"context"
	"errors"
	"slices"
)

func (r *Memory) agentSessions(ctx context.Context, project, id, platform string, limit, offset int) (M, error) {
	result := M{"hasMore": false}
	err := r.store.View(func(tx *Store) error {
		scope, err := readRelayScope(tx, M{"project": project}, true)
		if err != nil {
			return err
		}
		rows := []M{}
		if id == "" {
			items, err := tx.Query(`SELECT id AS conversationId,platform,updated_at AS updatedAt FROM conversations
				WHERE id IN (SELECT value FROM json_each(?)) AND external_id NOT LIKE 'memodock-exchange-%'
				AND (?='' OR platform=?) ORDER BY updated_at DESC,id LIMIT ? OFFSET ?`, scope.ids, platform, platform, limit+1, offset)
			if err != nil {
				return err
			}
			rows = append(rows, items...)
		} else {
			if scope.scope[id] == nil || truth(scope.scope[id]["imported"]) {
				return errors.New("Session unavailable in this project")
			}
			result["conversationId"], result["platform"] = id, scope.scope[id]["platform"]
			// 只对可以显示的消息计数，多读一条决定能否继续向前翻页。
			skip := offset
			err = tx.eachRow(`SELECT seq,role,content,created_at AS createdAt FROM messages
				WHERE conversation_id=? AND role IN ('user','assistant') AND length(CAST(content AS BLOB))<=32000
				ORDER BY seq DESC`, []any{id}, func(row M) (bool, error) {
				if err := ctx.Err(); err != nil {
					return false, err
				}
				excerpt := memorySafe(str(row["content"]), project, nil)
				if excerpt == "" || blockedText(excerpt) {
					return false, nil
				}
				if skip > 0 {
					skip--
					return false, nil
				}
				item := pick(row, "seq", "role", "createdAt")
				item["excerpt"] = storeClip(excerpt, 800)
				rows = append(rows, item)
				return len(rows) > limit, nil
			})
			if err != nil {
				return err
			}
		}
		if len(rows) > limit {
			result["hasMore"], result["nextOffset"] = true, offset+limit
			rows = rows[:limit]
		}
		if id == "" {
			result["items"] = rows
		} else {
			slices.Reverse(rows)
			result["messages"] = rows
		}
		return nil
	})
	return result, err
}
