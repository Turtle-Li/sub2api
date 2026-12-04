package httproutes

// Contributor attaches a named route module using only data in its scope.
type Contributor[Scope any] struct {
	Name     string
	Register func(Scope)
}

// Registry preserves declaration order. Construct it once and use it to mount each router.
type Registry[Scope any] []Contributor[Scope]

func (r Registry[Scope]) Apply(scope Scope) {
	for _, contributor := range r {
		contributor.Register(scope)
	}
}
