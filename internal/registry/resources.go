package registry

import "strconv"

// Discovery is a projection of current access, never a grant. The player
// endpoints independently resolve account linkage and enforce lifecycle rules.
func resources(st *State, actor string) []map[string]any {
	rows := []map[string]any{{"type": "account", "id": "me", "permission": "self"}}
	level := "registrar"
	switch st.Roles[actor] {
	case PVOwner:
		level = "owner"
	case ServerOwner:
	default:
		return rows
	}
	rows = append(rows, map[string]any{"type": "platform", "id": "pv", "permission": level})
	ids := make([]int32, 0, len(st.Servers))
	for id := range st.Servers {
		ids = append(ids, id)
	}
	sortIDs(ids)
	for _, id := range ids {
		server, err := owned(st, actor, id)
		if err != nil {
			continue
		}
		permission := "administrator"
		if server.Owner == actor {
			permission = "owner"
		}
		names := map[string]string{}
		for lang, loc := range server.Localizations {
			names[lang] = loc.Name
		}
		rows = append(rows, map[string]any{"type": "world", "id": strconv.Itoa(int(id)), "permission": permission, "names": names})
	}
	return rows
}
