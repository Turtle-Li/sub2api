package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

type creativeCanvasRepository struct{ db *sql.DB }

func NewCreativeCanvasRepository(db *sql.DB) service.CreativeCanvasStore {
	return &creativeCanvasRepository{db}
}

const boardFields = `id::text,title,revision,updated_at`

func (r *creativeCanvasRepository) List(ctx context.Context, u int64) ([]service.CanvasSummary, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+boardFields+`,document FROM creative_canvases WHERE user_id=$1 ORDER BY updated_at DESC,id`, u)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []service.CanvasSummary{}
	for rows.Next() {
		var b service.CanvasSummary
		var raw []byte
		if err = rows.Scan(&b.ID, &b.Title, &b.Revision, &b.UpdatedAt, &raw); err != nil {
			return nil, err
		}
		var doc service.CanvasDocument
		if err = json.Unmarshal(raw, &doc); err != nil {
			return nil, fmt.Errorf("decode canvas summary document: %w", err)
		}
		b.SetDocumentSummary(doc)
		items = append(items, b)
	}
	return items, rows.Err()
}
func emptyBoard() service.CreativeCanvas {
	return service.CreativeCanvas{Document: service.CanvasDocument{Viewport: service.CanvasViewport{Zoom: 1}, Nodes: []service.CanvasNode{}, Edges: []service.CanvasEdge{}}, Assets: map[string]service.CanvasAsset{}, Attempts: []service.CanvasAttempt{}}
}
func (r *creativeCanvasRepository) Create(ctx context.Context, u int64, q service.CanvasCreate) (service.CreativeCanvas, error) {
	if _, err := q.ValidatedLineage(); err != nil {
		return service.CreativeCanvas{}, err
	}
	return r.create(ctx, u, q, "")
}

func (r *creativeCanvasRepository) Duplicate(ctx context.Context, u int64, sourceID, title string) (service.CreativeCanvas, error) {
	if !service.CanvasID(sourceID) {
		return service.CreativeCanvas{}, service.ErrCanvasNotFound
	}
	return r.create(ctx, u, service.CanvasCreate{Title: title}, sourceID)
}

func (r *creativeCanvasRepository) create(ctx context.Context, u int64, q service.CanvasCreate, sourceID string) (service.CreativeCanvas, error) {
	b := emptyBoard()
	title := q.Title
	if q.Document != nil {
		b.Document = *q.Document
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return b, err
	}
	defer func() { _ = tx.Rollback() }()
	var user int64
	// Serialize the per-owner cap, including two different tabs creating their first board at once.
	if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, u).Scan(&user); err != nil {
		return b, err
	}
	if sourceID != "" {
		source, err := canvasRead(ctx, tx, u, sourceID, false)
		if err != nil {
			return b, err
		}
		title, err = service.CanvasDuplicateTitle(source.Title, title)
		if err != nil {
			return b, err
		}
		b.Document = source.Document.Duplicate()
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM creative_canvases WHERE user_id=$1`, u).Scan(&count); err != nil {
		return b, err
	}
	if count >= service.CanvasMaxBoards {
		return b, service.ErrCanvasLimit
	}
	raw, err := json.Marshal(b.Document)
	if err != nil {
		return b, err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO creative_canvases(id,user_id,title,document) VALUES($1,$2,$3,$4::jsonb) RETURNING `+boardFields, uuid.NewString(), u, title, string(raw)).Scan(&b.ID, &b.Title, &b.Revision, &b.UpdatedAt)
	if err != nil {
		return b, err
	}
	b.SetDocumentSummary(b.Document)
	return b, tx.Commit()
}
func canvasRead(ctx context.Context, tx *sql.Tx, u int64, id string, lock bool) (service.CreativeCanvas, error) {
	b := emptyBoard()
	var doc []byte
	q := `SELECT ` + boardFields + `,document FROM creative_canvases WHERE user_id=$1 AND id=$2`
	if lock {
		q += ` FOR UPDATE`
	}
	err := tx.QueryRowContext(ctx, q, u, id).Scan(&b.ID, &b.Title, &b.Revision, &b.UpdatedAt, &doc)
	if errors.Is(err, sql.ErrNoRows) {
		return b, service.ErrCanvasNotFound
	}
	if err != nil {
		return b, err
	}
	if err = json.Unmarshal(doc, &b.Document); err != nil {
		return b, err
	}
	b.SetDocumentSummary(b.Document)
	return b, nil
}
func (r *creativeCanvasRepository) Get(ctx context.Context, u int64, id string) (service.CreativeCanvas, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return service.CreativeCanvas{}, err
	}
	defer func() { _ = tx.Rollback() }()
	b, err := canvasRead(ctx, tx, u, id, false)
	if err != nil {
		return b, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT node_id::text,request_id::text,created_at FROM creative_canvas_attempts WHERE user_id=$1 AND canvas_id=$2 ORDER BY created_at,request_id`, u, id)
	if err != nil {
		return b, err
	}
	defer func() { _ = rows.Close() }()
	live := map[string]bool{}
	for _, n := range b.Document.Nodes {
		live[n.ID] = n.Kind == "video-draft"
	}
	for rows.Next() {
		var a service.CanvasAttempt
		if err = rows.Scan(&a.NodeID, &a.RequestID, &a.CreatedAt); err != nil {
			return b, err
		}
		if live[a.NodeID] {
			b.Attempts = append(b.Attempts, a)
		}
	}
	if err = rows.Err(); err != nil {
		return b, err
	}
	return b, tx.Commit()
}

type canvasBindingSnapshot struct {
	service.CanvasDraftInput
	Edges []service.CanvasEdge `json:"edges,omitempty"`
}

// Keep legacy image, video and text identities unchanged. Role-bearing bindings also persist
// edge identities, so deleting and later restoring a draft cannot substitute an equivalent edge.
func canvasInputSnapshot(in service.CanvasDraftInput, edges []service.CanvasEdge) ([]byte, error) {
	if len(in.Characters) > 0 || slices.ContainsFunc(edges, func(e service.CanvasEdge) bool { return e.Role != "" }) {
		return json.Marshal(canvasBindingSnapshot{CanvasDraftInput: in, Edges: edges})
	}
	if in.VideoID != "" {
		return json.Marshal(in.CanvasInput)
	}
	return json.Marshal(in.Image)
}

func decodeCanvasInputSnapshot(data []byte) (canvasBindingSnapshot, error) {
	var v struct {
		*service.CanvasImage
		canvasBindingSnapshot
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &v); err != nil {
			return canvasBindingSnapshot{}, err
		}
	}
	if v.CanvasImage != nil {
		v.Image = v.CanvasImage
	}
	return v.canvasBindingSnapshot, nil
}

func (r *creativeCanvasRepository) Save(ctx context.Context, u int64, id string, update service.CanvasUpdate) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	b, err := canvasRead(ctx, tx, u, id, true)
	if err != nil {
		return err
	}
	if b.Revision != update.Revision {
		return service.ErrCanvasConflict
	}
	oldLineage, err := b.Document.Lineage()
	if err != nil {
		return err
	}
	lineage, err := update.Document.ValidatedLineage()
	if err != nil {
		return err
	}
	required := max(b.Document.RequiredGraphVersion(), update.Document.RequiredGraphVersion())
	if err := service.CheckCanvasGraphVersion(update.GraphVersion, required); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT request_id::text,node_id::text,source_image FROM creative_canvas_attempts WHERE user_id=$1 AND canvas_id=$2`, u, id)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	bound := map[string]string{}
	sources := map[string][]canvasBindingSnapshot{}
	for rows.Next() {
		var a, n string
		var data []byte
		if err = rows.Scan(&a, &n, &data); err != nil {
			return err
		}
		source, err := decodeCanvasInputSnapshot(data)
		if err != nil {
			return err
		}
		bound[a] = n
		sources[n] = append(sources[n], source)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, incoming := range lineage.Incoming {
		for _, edge := range incoming {
			if edge.TakeID != "" && bound[edge.TakeID] != edge.Source {
				return service.ErrCanvasInvalid
			}
		}
	}
	for _, n := range update.Document.Nodes {
		if n.PinnedID != "" && bound[n.PinnedID] != n.ID {
			return service.ErrCanvasInvalid
		}
		originals := sources[n.ID]
		if len(originals) == 0 {
			continue
		}
		input, edges := lineage.DraftInput(n.ID), lineage.Incoming[n.ID]
		// Binding a take does not bump the revision, so an editor can pass the revision check while
		// unaware of the new binding: report a bound source change as a reloadable conflict.
		if _, existed := oldLineage.Input[n.ID]; existed &&
			(!slices.Equal(oldLineage.Incoming[n.ID], edges) || !canvasRetainsUpstream(n.ID, oldLineage, lineage)) {
			return service.ErrCanvasBoundSource
		}
		for _, original := range originals {
			if n.Kind != "video-draft" || !original.Equal(input) ||
				(len(original.Edges) > 0 && !slices.Equal(original.Edges, edges)) {
				return service.ErrCanvasBoundSource
			}
		}
	}
	raw, err := json.Marshal(update.Document)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE creative_canvases SET title=$3,document=$4::jsonb,revision=revision+1,updated_at=now() WHERE user_id=$1 AND id=$2`, u, id, update.Title, string(raw))
	if err != nil {
		return err
	}
	return tx.Commit()
}

// A bound draft depends on each direct source, and on the primary ancestors of unpinned inputs.
// Compare node identities even when a replacement resolves to the same media (or to text).
func canvasRetainsUpstream(draft string, old, next service.CanvasLineage) bool {
	for _, edge := range old.Incoming[draft] {
		for {
			if _, exists := next.Input[edge.Source]; !exists {
				return false
			}
			if edge.TakeID != "" {
				break
			}
			parent, inherits := old.Parent[edge.Source]
			if !inherits {
				break
			}
			edge = parent
		}
	}
	return true
}

func (r *creativeCanvasRepository) Remove(ctx context.Context, u int64, id string, rev int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	b, err := canvasRead(ctx, tx, u, id, true)
	if err != nil {
		return err
	}
	if b.Revision != rev {
		return service.ErrCanvasConflict
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM creative_canvases WHERE user_id=$1 AND id=$2`, u, id)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (r *creativeCanvasRepository) Bind(ctx context.Context, u int64, id, node, request string, revision int64, graphVersion int) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	b, err := canvasRead(ctx, tx, u, id, true)
	if err != nil {
		return err
	}
	if b.Revision != revision {
		return service.ErrCanvasConflict
	}
	if !slices.ContainsFunc(b.Document.Nodes, func(n service.CanvasNode) bool { return n.ID == node && n.Kind == "video-draft" }) {
		return service.ErrCanvasNotFound
	}
	lineage, err := b.Document.Lineage()
	if err != nil {
		return err
	}
	if err := service.CheckCanvasGraphVersion(graphVersion, lineage.RequiredGraphVersionForDraft(node)); err != nil {
		return err
	}
	source, err := canvasInputSnapshot(lineage.DraftInput(node), lineage.Incoming[node])
	if err != nil {
		return err
	}
	var board, n string
	var sameInput bool
	err = tx.QueryRowContext(ctx, `SELECT canvas_id::text,node_id::text,source_image IS NOT DISTINCT FROM $3::jsonb FROM creative_canvas_attempts WHERE user_id=$1 AND request_id=$2`, u, request, string(source)).Scan(&board, &n, &sameInput)
	if err == nil {
		if board == id && n == node && sameInput {
			return nil
		}
		return service.ErrCanvasRequestAlreadyBound
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var count, nodeCount int
	var claimed bool
	var different bool
	err = tx.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER(WHERE node_id=$3),coalesce(bool_or(node_id=$3 AND source_image IS DISTINCT FROM $4::jsonb),false),EXISTS(SELECT 1 FROM video_studio_jobs WHERE user_id=$1 AND id=$5) FROM creative_canvas_attempts WHERE user_id=$1 AND canvas_id=$2`, u, id, node, string(source), request).Scan(&count, &nodeCount, &different, &claimed)
	if err != nil {
		return err
	}
	if different {
		return service.ErrCanvasBoundSource
	}
	if claimed {
		return service.ErrCanvasRequestAlreadySubmitted
	}
	if count >= service.CanvasMaxAttempts || nodeCount >= service.CanvasMaxDraftAttempts {
		return service.ErrCanvasLimit
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO creative_canvas_attempts(user_id,canvas_id,node_id,request_id,source_image) VALUES($1,$2,$3,$4,$5::jsonb) ON CONFLICT(user_id,request_id) DO NOTHING`, u, id, node, request, string(source))
	if err != nil {
		return err
	}
	added, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if added != 1 {
		return service.ErrCanvasBindRace
	}
	return tx.Commit()
}
func (r *creativeCanvasRepository) ResolveImages(ctx context.Context, u int64, in []service.CanvasImage) (map[service.CanvasImage]bool, error) {
	out := map[service.CanvasImage]bool{}
	if len(in) == 0 {
		return out, nil
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT p.route,p."batchId",p."itemId",p.index,i.provider_source_object FROM jsonb_to_recordset($2::jsonb) AS p(route bigint,"batchId" text,"itemId" text,index int)
 JOIN batch_image_jobs j ON j.batch_id=p."batchId" AND j.user_id=$1 AND j.api_key_id=p.route
 JOIN batch_image_items i ON i.job_id=j.batch_id AND i.custom_id=p."itemId"
 WHERE j.user_deleted_at IS NULL AND j.output_deleted_at IS NULL AND (j.output_expires_at IS NULL OR j.output_expires_at>now()) AND j.status='completed' AND i.status='success' AND p.index>=0 AND p.index<i.image_count`, u, string(raw))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s service.CanvasImage
		var source *string
		if err = rows.Scan(&s.Route, &s.Batch, &s.Item, &s.Index, &source); err != nil {
			return nil, err
		}
		out[s] = !service.IsArchivedBatchImageItem(&service.BatchImageItem{ProviderSourceObject: source})
	}
	return out, rows.Err()
}
func (r *creativeCanvasRepository) ReadJobs(ctx context.Context, u int64, ids []string) ([]service.VideoStudioJob, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx, studioJobSelect+`AND j.id=ANY($2::uuid[])`, u, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []service.VideoStudioJob
	for rows.Next() {
		j, e := scanStudioJob(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
