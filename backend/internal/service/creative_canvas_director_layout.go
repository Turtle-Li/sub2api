package service

import (
	"cmp"
	"math"
	"slices"
)

const (
	canvasStoryboardCardWidth   = 296
	canvasStoryboardNoteHeight  = 232
	canvasStoryboardDraftHeight = 412

	canvasDirectorBase      = 80
	canvasDirectorBelowGap  = 120
	canvasDirectorGapX      = 104
	canvasDirectorNoteGapY  = 28
	canvasDirectorNoteStepY = canvasStoryboardNoteHeight + canvasDirectorNoteGapY
	canvasDirectorShotStepX = canvasStoryboardCardWidth + canvasDirectorGapX
	canvasDirectorShotGapY  = 96
	canvasDirectorShotStepY = canvasStoryboardDraftHeight + canvasDirectorShotGapY
	canvasDirectorPadLeft   = 32
	canvasDirectorPadRight  = 56
	canvasDirectorPadTop    = 52
	canvasDirectorPadBottom = 36
)

type canvasDirectorGallery struct {
	anchorX, anchorY, shotX, shotY float64
	cols                           int
	frame                          canvasDirectorRect
}

func canvasStoryboardColumnsForCount(shots int) int {
	switch {
	case shots <= 3:
		return max(1, shots)
	case shots == 4:
		return 2
	case shots <= 6:
		return 3
	default:
		return 4
	}
}

func placeCanvasDirectorGallery(anchors, shots int, occupied []canvasDirectorRect, grouped bool) (canvasDirectorGallery, error) {
	var anchorHeight, shotHeight, shotOffsetX float64
	width := float64(canvasStoryboardCardWidth)
	if anchors > 0 {
		anchorHeight = float64(canvasStoryboardNoteHeight + (anchors-1)*canvasDirectorNoteStepY)
		shotOffsetX = canvasDirectorShotStepX
	}
	cols := canvasStoryboardColumnsForCount(shots)
	if shotRows := (shots + cols - 1) / cols; shotRows > 0 {
		shotHeight = float64(canvasStoryboardDraftHeight + (shotRows-1)*canvasDirectorShotStepY)
		width = shotOffsetX + float64(canvasStoryboardCardWidth+(cols-1)*canvasDirectorShotStepX)
	}
	height := math.Max(anchorHeight, shotHeight)
	var insetX, insetY float64
	if grouped {
		insetX, insetY = canvasDirectorPadLeft, canvasDirectorPadTop
		width += canvasDirectorPadLeft + canvasDirectorPadRight
		height += canvasDirectorPadTop + canvasDirectorPadBottom
	}
	frame, ok := findCanvasDirectorGalleryFrame(canvasDirectorBase-insetX, insetY, width, height, occupied)
	if !ok {
		return canvasDirectorGallery{}, ErrCanvasInvalid
	}
	x, y := frame.left+insetX, frame.top+insetY
	return canvasDirectorGallery{
		anchorX: x,
		anchorY: y + math.Max(0, (shotHeight-anchorHeight)/2),
		shotX:   x + shotOffsetX,
		shotY:   y + math.Max(0, (anchorHeight-shotHeight)/2),
		cols:    cols,
		frame:   frame,
	}, nil
}

func findCanvasDirectorGalleryFrame(x, insetY, width, height float64, occupied []canvasDirectorRect) (canvasDirectorRect, bool) {
	belowY := float64(canvasDirectorBase)
	var occupiedBounds canvasDirectorRect
	if len(occupied) > 0 {
		occupiedBounds = occupied[0]
		for _, r := range occupied[1:] {
			occupiedBounds = occupiedBounds.union(r)
		}
		belowY = math.Round(occupiedBounds.bottom + canvasDirectorBelowGap)
	}
	if frame := canvasDirectorFrame(x, belowY-insetY, width, height); frame.available(occupied) {
		return frame, true
	}
	if len(occupied) > 0 {
		aboveY := math.Floor(occupiedBounds.top - canvasDirectorBelowGap - height)
		if frame := canvasDirectorFrame(x, aboveY, width, height); frame.available(occupied) {
			return frame, true
		}
	}

	// Round obstacles outward so the block keeps exact whole-pixel offsets even after a scan.
	blockers := make([]canvasDirectorRect, len(occupied))
	for i, r := range occupied {
		blockers[i] = canvasDirectorRect{math.Floor(r.left), math.Floor(r.top), math.Ceil(r.right), math.Ceil(r.bottom)}
	}
	board := canvasDirectorBoardBounds()
	nearOrigin := board
	nearOrigin.left, nearOrigin.top = x, canvasDirectorBase-insetY
	if frame, ok := findCanvasDirectorRect(nearOrigin, width, height, blockers); ok {
		return frame, true
	}
	return findCanvasDirectorRect(board, width, height, blockers)
}

func (g canvasDirectorGallery) anchorPosition(i int) (float64, float64) {
	return g.anchorX, g.anchorY + float64(i*canvasDirectorNoteStepY)
}

func (g canvasDirectorGallery) shotPosition(i int) (float64, float64) {
	return g.shotX + float64(i%g.cols*canvasDirectorShotStepX),
		g.shotY + float64(i/g.cols*canvasDirectorShotStepY)
}

type canvasDirectorRect struct {
	left, top, right, bottom float64
}

func canvasDirectorFrame(x, y, width, height float64) canvasDirectorRect {
	return canvasDirectorRect{left: x, top: y, right: x + width, bottom: y + height}
}

func canvasDirectorBoardBounds() canvasDirectorRect {
	return canvasDirectorRect{-canvasMaxCoordinate, -canvasMaxCoordinate, canvasMaxCoordinate, canvasMaxCoordinate}
}

func canvasDirectorCard(n CanvasNode) canvasDirectorRect {
	// Defaults mirror creative-canvas/document.ts; only notes and groups store custom sizes.
	w, h := float64(canvasStoryboardCardWidth), n.Height
	if n.Kind == CanvasNodeKindGroup {
		w = 520
	}
	if n.Width != 0 {
		w = n.Width
	}
	if h == 0 {
		switch n.Kind {
		case "image":
			h = 344
		case "video":
			h = 364
		case "video-draft":
			h = canvasStoryboardDraftHeight
		case "note":
			h = canvasStoryboardNoteHeight
		case CanvasNodeKindGroup:
			h = 360
		}
	}
	return canvasDirectorFrame(n.X, n.Y, w, h)
}

func (r canvasDirectorRect) union(other canvasDirectorRect) canvasDirectorRect {
	return canvasDirectorRect{
		left: math.Min(r.left, other.left), top: math.Min(r.top, other.top),
		right: math.Max(r.right, other.right), bottom: math.Max(r.bottom, other.bottom),
	}
}

func (r canvasDirectorRect) setGroup(group *CanvasNode) {
	group.X, group.Y = r.left, r.top
	group.Width, group.Height = canvasDirectorEnclosingSize(r.left, r.right), canvasDirectorEnclosingSize(r.top, r.bottom)
}

func canvasDirectorEnclosingSize(start, end float64) float64 {
	size := end - start
	if start+size < end {
		return math.Nextafter(size, math.Inf(1))
	}
	return size
}

func (r canvasDirectorRect) withinCanvas() bool {
	return canvasCoord(r.left) && canvasCoord(r.top) && canvasCoord(r.right) && canvasCoord(r.bottom)
}

func (r canvasDirectorRect) overlaps(other canvasDirectorRect) bool {
	return r.left < other.right && r.right > other.left && r.top < other.bottom && r.bottom > other.top
}

func (r canvasDirectorRect) available(occupied []canvasDirectorRect) bool {
	return r.withinCanvas() && !slices.ContainsFunc(occupied, r.overlaps)
}

// Scan at the bounds or just after a blocker; gaps between those edges cannot open up a new fit.
func findCanvasDirectorRect(area canvasDirectorRect, width, height float64, occupied []canvasDirectorRect) (canvasDirectorRect, bool) {
	lastY := area.bottom - height
	if area.top > lastY || area.left+width > area.right {
		return canvasDirectorRect{}, false
	}
	rows := []float64{area.top}
	for _, blocker := range occupied {
		if blocker.bottom > area.top && blocker.bottom <= lastY && blocker.left < area.right && blocker.right > area.left {
			rows = append(rows, blocker.bottom)
		}
	}
	byLeft := slices.Clone(occupied)
	slices.SortFunc(byLeft, func(a, b canvasDirectorRect) int { return cmp.Compare(a.left, b.left) })
	slices.Sort(rows)
	for _, y := range slices.Compact(rows) {
		frame := canvasDirectorFrame(area.left, y, width, height)
		for _, blocker := range byLeft {
			if frame.right <= blocker.left {
				break
			}
			if frame.overlaps(blocker) {
				frame = canvasDirectorFrame(blocker.right, y, width, height)
			}
		}
		if frame.right <= area.right && frame.bottom <= area.bottom {
			return frame, true
		}
	}
	return canvasDirectorRect{}, false
}

func placeCanvasDirectorAttachedNote(note *CanvasNode, target CanvasNode, occupied []canvasDirectorRect) (canvasDirectorRect, bool) {
	note.X, note.Y = target.X-canvasDirectorShotStepX, target.Y
	if frame := canvasDirectorCard(*note); frame.available(occupied) {
		return frame, true
	}
	note.X, note.Y = target.X, target.Y-canvasDirectorNoteStepY
	frame := canvasDirectorCard(*note)
	return frame, frame.available(occupied)
}

// place keeps the request's node order while arranging source-anchored chains before the detached gallery.
func (q CanvasDirectorPatchRequest) place(nodes []CanvasNode, old CanvasDocument, index map[string]int) error {
	anchorStart := len(old.Nodes)
	shotStart := anchorStart + len(q.AddAnchors)
	existing, anchors, shots := nodes[:anchorStart], nodes[anchorStart:shotStart], nodes[shotStart:]
	space := canvasDirectorPlacementSpace{cards: make([]canvasDirectorRect, 0, len(nodes)), groups: make(map[int]canvasDirectorRect)}
	for i, n := range existing {
		if n.Kind == CanvasNodeKindGroup {
			space.groups[i] = canvasDirectorCard(n)
		} else {
			space.cards = append(space.cards, canvasDirectorCard(n))
		}
	}
	groups := make(map[int]*canvasDirectorContinuationGrid)
	var parents map[string]CanvasEdge
	var grid *canvasDirectorContinuationGrid
	var galleryShots []int
	groupIndex := -1
	for i, shot := range q.AppendShots {
		var parent canvasDirectorRect
		switch {
		case shot.AfterNodeID != "":
			source := existing[index[shot.AfterNodeID]]
			parent = canvasDirectorCard(source)
			groupIndex = canvasDirectorGroupAt(existing, parent)
			if groupIndex >= 0 {
				grid = groups[groupIndex]
				if grid == nil {
					grid = newCanvasDirectorGroupedContinuation(existing, groupIndex)
					groups[groupIndex] = grid
				}
			} else {
				grid = newCanvasDirectorUngroupedContinuation(parent)
				if parents == nil {
					lineage, err := old.Lineage()
					if err != nil {
						return err
					}
					parents = lineage.Parent
				}
				// Recover the starting column from the prior primary chain, but not from a group it left.
				for edge, ok := parents[source.ID]; ok; edge, ok = parents[source.ID] {
					source = existing[index[edge.Source]]
					ancestor := canvasDirectorCard(source)
					if canvasDirectorGroupAt(existing, ancestor) >= 0 {
						break
					}
					grid.rowOriginX = ancestor.left
					grid.cards = append(grid.cards, ancestor)
				}
			}
		case grid != nil && shot.continuesPrevious(i):
			parent = canvasDirectorCard(shots[i-1])
		default:
			galleryShots = append(galleryShots, i)
			grid = nil
			continue
		}
		frame, err := placeCanvasDirectorContinuation(parent, space, grid, groupIndex)
		if err != nil {
			return err
		}
		shots[i].X, shots[i].Y = frame.left, frame.top
		space.cards = append(space.cards, frame)
		if grid.group != nil {
			bounds := canvasDirectorCard(*grid.group)
			space.groups[groupIndex] = bounds
			if !bounds.containsCenter(frame) {
				grid = newCanvasDirectorUngroupedContinuation(frame)
				groupIndex = -1
				continue
			}
		}
		grid.cards = append(grid.cards, frame)
	}
	for i, grid := range groups {
		existing[i] = *grid.group
	}

	var galleryAnchors []int
	for i, add := range q.AddAnchors {
		usedInShots := add.Key != "" && slices.ContainsFunc(q.AppendShots, func(shot CanvasDirectorAppendShot) bool {
			return slices.Contains(shot.AnchorKeys, add.Key)
		})
		if len(add.AttachToNodeIDs) > 0 && !usedInShots {
			target := existing[index[add.AttachToNodeIDs[0]]]
			targetGroupIndex := canvasDirectorGroupAt(existing, canvasDirectorCard(target))
			if frame, ok := placeCanvasDirectorAttachedNote(&anchors[i], target, space.outsideOtherGroups(targetGroupIndex)); ok {
				space.cards = append(space.cards, frame)
				continue
			}
		}
		galleryAnchors = append(galleryAnchors, i)
	}
	if len(galleryAnchors) == 0 && len(galleryShots) == 0 {
		return nil
	}
	layout, err := placeCanvasDirectorGallery(len(galleryAnchors), len(galleryShots), space.outsideOtherGroups(-1), false)
	if err != nil {
		return err
	}
	for i, idx := range galleryAnchors {
		anchors[idx].X, anchors[idx].Y = layout.anchorPosition(i)
	}
	for i, idx := range galleryShots {
		shots[idx].X, shots[idx].Y = layout.shotPosition(i)
	}
	return nil
}
