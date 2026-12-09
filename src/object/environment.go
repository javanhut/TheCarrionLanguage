package object

import (
	"maps"
	"sync"
)

import "github.com/javanhut/TheCarrionLanguage/src/debug"

// environment.go
// Environment is safe for concurrent use: diverge blocks share their
// enclosing scopes with the code that spawned them.
type Environment struct {
	mu          sync.RWMutex
	store       map[string]Object
	outer       *Environment
	debugConfig *debug.Config
	globalVars  map[string]bool // tracks which variables are declared as global
	nonlocals   map[string]bool // tracks which variables are declared nonlocal
}

func NewEnvironment() *Environment {
	s := make(map[string]Object)
	g := make(map[string]bool)
	return &Environment{store: s, outer: nil, globalVars: g}
}

func NewEnclosedEnvironment(outer *Environment) *Environment {
	// Pre-size for typical method/closure environments (self + a few params)
	s := make(map[string]Object, 4)
	return &Environment{store: s, outer: outer, globalVars: nil}
}

func (e *Environment) Get(name string) (Object, bool) {
	for env := e; env != nil; env = env.outer {
		if obj, ok := env.GetLocal(name); ok {
			return obj, true
		}
	}
	return nil, false
}

func (e *Environment) Set(name string, val Object) Object {
	e.mu.Lock()
	e.store[name] = val
	e.mu.Unlock()
	return val
}

func (e *Environment) GetNames() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	names := make([]string, 0, len(e.store))
	for name := range e.store {
		names = append(names, name)
	}
	return names
}

func (e *Environment) GetOuter() *Environment {
	return e.outer
}

// SetDebugConfig sets the debug configuration for this environment
func (e *Environment) SetDebugConfig(config *debug.Config) {
	e.debugConfig = config
}

// GetDebugConfig returns the debug configuration
func (e *Environment) GetDebugConfig() *debug.Config {
	if e.debugConfig != nil {
		return e.debugConfig
	}
	if e.outer != nil {
		return e.outer.GetDebugConfig()
	}
	return nil
}

// MarkGlobal marks a variable as global in the current environment
func (e *Environment) MarkGlobal(name string) {
	if e.globalVars == nil {
		e.globalVars = make(map[string]bool)
	}
	e.globalVars[name] = true
}

// IsGlobal checks if a variable is marked as global in this environment
func (e *Environment) IsGlobal(name string) bool {
	return e.globalVars[name]
}

// SetGlobal sets a variable in the global scope (outermost environment)
func (e *Environment) SetGlobal(name string, val Object) Object {
	// Find the outermost environment (global scope)
	globalEnv := e
	for globalEnv.outer != nil {
		globalEnv = globalEnv.outer
	}
	return globalEnv.Set(name, val)
}

// SetWithGlobalCheck assigns name, honouring global and nonlocal declarations.
func (e *Environment) SetWithGlobalCheck(name string, val Object) Object {
	if e.IsGlobal(name) {
		return e.SetGlobal(name, val)
	}
	if e.IsNonlocal(name) {
		for o := e.outer; o != nil; o = o.outer {
			if _, ok := o.GetLocal(name); ok {
				return o.Set(name, val)
			}
		}
	}
	return e.Set(name, val)
}

// MarkNonlocal declares that name refers to a binding in an enclosing scope.
func (e *Environment) MarkNonlocal(name string) {
	if e.nonlocals == nil {
		e.nonlocals = make(map[string]bool)
	}
	e.nonlocals[name] = true
}

func (e *Environment) IsNonlocal(name string) bool {
	return e.nonlocals[name]
}

// GetLocal looks name up in this scope only, never in enclosing ones.
func (e *Environment) GetLocal(name string) (Object, bool) {
	e.mu.RLock()
	obj, ok := e.store[name]
	e.mu.RUnlock()
	return obj, ok
}

// HasEnclosing reports whether an enclosing scope binds name.
func (e *Environment) HasEnclosing(name string) bool {
	if e.outer == nil {
		return false
	}
	_, ok := e.outer.Get(name)
	return ok
}

// GetStore returns a copy of the environment's store for external access
func (e *Environment) GetStore() map[string]Object {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return maps.Clone(e.store)
}
