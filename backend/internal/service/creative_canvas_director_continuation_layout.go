package service

import (
	"cmp"
	"math"
	"slices"
)

const (
	canvasDirectorPatchWrapCols = 3
	canvasDirectorRowTolerance  = canvasStoryboardDraftHeight / 2
)

type canvasDirectorContinuationGrid struct {
	group      *CanvasNode
	rowOriginX float64
	maxRowCols int
	cards      []canvasDirectorRect
}

func newCanvasDirectorGroupedContinuation(nodes []CanvasNode, index int) *canvasDirectorContinuationGrid {
	group := nodes[index]
	bounds := canvasDirectorCard(group)
	grid := &canvasDirectorContinuationGrid{group: &group, rowOriginX: math.Inf(1)}
	for _, node := range nodes {
		if canvasDirectorMediaSource(node) {
			card := canvasDirectorCard(node)
			if bounds.containsCenter(card) {
				grid.rowOriginX = math.Min(grid.rowOriginX, card.left)
				grid.cards = append(grid.cards, card)
			}
		}
	}
	// Infer the column limit from the original rows, before the group can grow.
	slices.SortFunc(grid.cards, func(a, b canvasDirectorRect) int { return cmp.Compare(a.top, b.top) })
	rowCount, observedMaxCols := 0, 0
	first := 0
	for i, card := range grid.cards {
		if i == 0 || card.top-grid.cards[first].top >= canvasDirectorRowTolerance {
			rowCount++
			first = i
		}
		observedMaxCols = max(observedMaxCols, i-first+1)
	}
	if rowCount >= 2 && observedMaxCols >= 2 {
		grid.maxRowCols = observedMaxCols
	} else {
		grid.maxRowCols = max(canvasDirectorPatchWrapCols, observedMaxCols)
	}
	return grid
}

func newCanvasDirectorUngroupedContinuation(root canvasDirectorRect) *canvasDirectorContinuationGrid {
	return &canvasDirectorContinuationGrid{
		rowOriginX: root.left, maxRowCols: canvasDirectorPatchWrapCols, cards: []canvasDirectorRect{root},
	}
}

func (g *canvasDirectorContinuationGrid) rowLength(y float64) int {
	count := 0
	for _, card := range g.cards {
		if math.Abs(card.top-y) < canvasDirectorRowTolerance {
			count++
		}
	}
	return count
}

type canvasDirectorPlacementSpace struct {
	cards  []canvasDirectorRect
	groups map[int]canvasDirectorRect
}

func (s canvasDirectorPlacementSpace) outsideOtherGroups(groupIndex int) []canvasDirectorRect {
	if len(s.groups) == 0 {
		return s.cards
	}
	occupied := slices.Clone(s.cards)
	for i, bounds := range s.groups {
		if i != groupIndex {
			occupied = append(occupied, bounds)
		}
	}
	return occupied
}

func placeCanvasDirectorContinuation(parent canvasDirectorRect, space canvasDirectorPlacementSpace, grid *canvasDirectorContinuationGrid, groupIndex int) (canvasDirectorRect, error) {
	if !canvasCoord(parent.left) || !canvasCoord(parent.top) {
		return canvasDirectorRect{}, ErrCanvasInvalid
	}
	board := canvasDirectorBoardBounds()
	// Groups can overlap at their borders, but a new shot must not acquire a second owner.
	occupied := space.outsideOtherGroups(groupIndex)
	right := canvasDirectorShotFrame(parent.right+canvasDirectorGapX, parent.top)
	rightAtLimit := false
	if grid.rowLength(parent.top) < grid.maxRowCols && !slices.ContainsFunc(occupied, right.overlaps) {
		if right.withinCanvas() && (grid.group == nil || fitCanvasDirectorGroup(grid.group, right)) {
			return right, nil
		}
		rightAtLimit = true
	}

	bounds := parent
	if grid.group == nil {
		if frame, found := grid.wrappedShot(parent.top, board, occupied); found {
			return frame, nil
		}
	} else {
		bounds = canvasDirectorCard(*grid.group)
		if frame, found := grid.groupShot(parent.top, occupied, rightAtLimit); found {
			return frame, nil
		}
		occupied = space.outsideOtherGroups(-1)
		if right.withinCanvas() && !slices.ContainsFunc(occupied, right.overlaps) {
			return right, nil
		}
	}

	nearby := board
	nearby.left = math.Max(board.left, math.Min(bounds.left, parent.left)-canvasStoryboardCardWidth)
	nearby.top = math.Max(board.top, math.Min(bounds.top, parent.top)-canvasStoryboardDraftHeight)
	for _, area := range [...]canvasDirectorRect{nearby, board} {
		if frame, found := findCanvasDirectorRect(area, canvasStoryboardCardWidth, canvasStoryboardDraftHeight, occupied); found {
			return frame, nil
		}
	}
	return canvasDirectorRect{}, ErrCanvasInvalid
}

func (g *canvasDirectorContinuationGrid) wrappedShot(parentY float64, area canvasDirectorRect, occupied []canvasDirectorRect) (canvasDirectorRect, bool) {
	if g.rowOriginX+canvasStoryboardCardWidth > area.right {
		return canvasDirectorRect{}, false
	}
	for y := parentY + canvasDirectorShotStepY; y+canvasStoryboardDraftHeight <= area.bottom; y += canvasDirectorShotStepY {
		if y < area.top || g.rowLength(y) >= g.maxRowCols {
			continue
		}
		for col := range g.maxRowCols {
			frame := canvasDirectorShotFrame(g.rowOriginX+float64(col*canvasDirectorShotStepX), y)
			if frame.right > area.right {
				break
			}
			if frame.left >= area.left && frame.available(occupied) && (g.group == nil || fitCanvasDirectorGroup(g.group, frame)) {
				return frame, true
			}
		}
	}
	return canvasDirectorRect{}, false
}

func (g *canvasDirectorContinuationGrid) groupShot(parentY float64, occupied []canvasDirectorRect, rightAtLimit bool) (canvasDirectorRect, bool) {
	bounds := canvasDirectorCard(*g.group)
	if !bounds.withinCanvas() {
		return canvasDirectorRect{}, false
	}
	growth := canvasDirectorRect{
		left: math.Max(-canvasMaxCoordinate, bounds.right-canvasMaxNodeDimension), top: math.Max(-canvasMaxCoordinate, bounds.bottom-canvasMaxNodeDimension),
		right: math.Min(canvasMaxCoordinate, bounds.left+canvasMaxNodeDimension), bottom: math.Min(canvasMaxCoordinate, bounds.top+canvasMaxNodeDimension),
	}
	forward := canvasDirectorRect{left: bounds.left, top: bounds.top, right: growth.right, bottom: growth.bottom}
	gridArea := growth
	if rightAtLimit {
		// The right slot hit a size or canvas limit; try the existing left margin before expanding backward.
		gridArea = forward
	}
	if frame, found := g.wrappedShot(parentY, gridArea.groupContentArea(), occupied); found {
		return frame, true
	}
	inside := bounds.groupContentArea()
	below := inside
	below.top = math.Max(inside.top, parentY+canvasDirectorShotStepY)
	for _, area := range [...]canvasDirectorRect{below, inside, forward.groupContentArea(), growth.groupContentArea()} {
		if frame, found := findCanvasDirectorRect(area, canvasStoryboardCardWidth, canvasStoryboardDraftHeight, occupied); found && fitCanvasDirectorGroup(g.group, frame) {
			return frame, true
		}
	}
	return canvasDirectorRect{}, false
}

func canvasDirectorGroupAt(nodes []CanvasNode, card canvasDirectorRect) int {
	best, bestArea := -1, math.Inf(1)
	for i, node := range nodes {
		if node.Kind != CanvasNodeKindGroup {
			continue
		}
		r := canvasDirectorCard(node)
		if r.containsCenter(card) {
			// In overlapping groups, the tightest original enclosure owns this continuation.
			area := (r.right - r.left) * (r.bottom - r.top)
			if area < bestArea {
				best, bestArea = i, area
			}
		}
	}
	return best
}

func (r canvasDirectorRect) containsCenter(card canvasDirectorRect) bool {
	x, y := (card.left+card.right)/2, (card.top+card.bottom)/2
	return x >= r.left && x <= r.right && y >= r.top && y <= r.bottom
}

func fitCanvasDirectorGroup(group *CanvasNode, shot canvasDirectorRect) bool {
	old := canvasDirectorCard(*group)
	next := old.union(canvasDirectorRect{
		left: shot.left - canvasDirectorPadLeft, top: shot.top - canvasDirectorPadTop,
		right: shot.right + canvasDirectorPadRight, bottom: shot.bottom + canvasDirectorPadBottom,
	})
	resized := *group
	next.setGroup(&resized)
	if next.left == old.left && next.right == old.right {
		resized.Width = group.Width
	}
	if next.top == old.top && next.bottom == old.bottom {
		resized.Height = group.Height
	}
	if !resized.validStyle() || !canvasDirectorCard(resized).withinCanvas() {
		return false
	}
	*group = resized
	return true
}

func (r canvasDirectorRect) groupContentArea() canvasDirectorRect {
	return canvasDirectorRect{
		left: r.left + canvasDirectorPadLeft, top: r.top + canvasDirectorPadTop,
		right: r.right - canvasDirectorPadRight, bottom: r.bottom - canvasDirectorPadBottom,
	}
}

func canvasDirectorShotFrame(x, y float64) canvasDirectorRect {
	return canvasDirectorFrame(x, y, canvasStoryboardCardWidth, canvasStoryboardDraftHeight)
}
