package ent

import "entgo.io/ent/dialect/sql"

// SelectAccountProjection retains Ent's predicates, interceptors and typed JSON
// scanners while selecting computed SQL expressions under existing field names.
func (q *AccountQuery) SelectAccountProjection(columns []string, project func(*sql.Selector)) *AccountQuery {
	q.Select(columns...)
	q.modifiers = append(q.modifiers, project)
	return q
}
