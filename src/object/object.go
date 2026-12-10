package object

import (
	"bytes"
	"cmp"
	"fmt"
	"hash/fnv"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/javanhut/TheCarrionLanguage/src/ast"
)

type ObjectType string

type Object interface {
	Type() ObjectType
	Inspect() string
}

const (
	INTEGER_OBJ           = "INTEGER"
	FLOAT_OBJ             = "FLOAT"
	BOOLEAN_OBJ           = "BOOLEAN"
	NONE_OBJ              = "NONE"
	RETURN_VALUE_OBJ      = "RETURN_VALUE"
	ERROR_OBJ             = "ERROR"
	FUNCTION_OBJ          = "FUNCTION"
	STRING_OBJ            = "STRING"
	ARRAY_OBJ             = "ARRAY"
	BUILTIN_OBJ           = "BUILTIN"
	MAP_OBJ               = "MAP"
	TUPLE_OBJ             = "TUPLE"
	GRIMOIRE_OBJ          = "GRIMOIRE"
	INSTANCE_OBJ          = "INSTANCE"
	NAMESPACE_OBJ         = "NAMESPACE"
	GOROUTINE_OBJ         = "GOROUTINE"
	GOROUTINE_MANAGER_OBJ = "GOROUTINE_MANAGER"
	CAUGHT_ERROR_OBJ      = "CAUGHT_ERROR"
	STOP_OBJ              = "STOP"
	SKIP_OBJ              = "SKIP"
	SUPER_OBJ             = "SUPER"
	TIME_OBJ              = "TIME"
	DURATION_OBJ          = "DURATION"
)

var NONE = &None{Value: "None"}

type Integer struct {
	Value int64
}

func (i *Integer) Type() ObjectType { return INTEGER_OBJ }
func (i *Integer) Inspect() string  { return fmt.Sprintf("%d", i.Value) }

// integerCache caches small integers (-5 to 256) to avoid heap allocations.
const intCacheMin = -5
const intCacheMax = 256

var integerCache [intCacheMax - intCacheMin + 1]*Integer

func init() {
	for i := int64(intCacheMin); i <= intCacheMax; i++ {
		integerCache[i-intCacheMin] = &Integer{Value: i}
	}
}

// NewInteger returns an *Integer, using the cache for small values.
func NewInteger(value int64) *Integer {
	if value >= intCacheMin && value <= intCacheMax {
		return integerCache[value-intCacheMin]
	}
	return &Integer{Value: value}
}

type Float struct {
	Value float64
}

func (f *Float) Type() ObjectType { return FLOAT_OBJ }
func (f *Float) Inspect() string  { return FormatFloat(f.Value) }

// FormatFloat renders a float the way Python's repr does: the shortest
// string that round-trips, with ".0" on integral values.
func FormatFloat(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "inf"
	case math.IsInf(v, -1):
		return "-inf"
	case math.IsNaN(v):
		return "nan"
	}
	s := strconv.FormatFloat(v, 'g', -1, 64)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	return s
}

type Boolean struct {
	Value bool
}

func (b *Boolean) Type() ObjectType { return BOOLEAN_OBJ }
func (b *Boolean) Inspect() string {
	if b.Value {
		return "True"
	}
	return "False"
}

type None struct {
	Value string
}

func (n *None) Type() ObjectType { return NONE_OBJ }
func (n *None) Inspect() string  { return "None" }

type ReturnValue struct {
	Value Object
}

func (rv *ReturnValue) Type() ObjectType { return RETURN_VALUE_OBJ }
func (rv *ReturnValue) Inspect() string  { return rv.Value.Inspect() }

type Error struct {
	Message string
	Class   string // e.g. "ValueError"; empty means classify by message
}

func (e *Error) Type() ObjectType { return ERROR_OBJ }
func (e *Error) Inspect() string  { return "ERROR: " + e.Message }

// IsError checks if an object is any type of error (Error, ErrorWithTrace, EnhancedError, CustomError)
func IsError(obj Object) bool {
	if obj == nil {
		return false
	}
	switch obj.Type() {
	case ERROR_OBJ, CUSTOM_ERROR_OBJ, CAUGHT_ERROR_OBJ:
		return true
	default:
		// Also check for types that might not have standard ObjectType
		switch obj.(type) {
		case *Error, *ErrorWithTrace, *EnhancedError, *CaughtError:
			return true
		}
		return false
	}
}

type Function struct {
	// Parameters holds function parameters, either simple identifiers or full Parameter nodes
	Parameters  []ast.Expression
	ReturnType  ast.Expression
	Body        *ast.BlockStatement
	Env         *Environment
	IsAbstract  bool
	IsPrivate   bool
	IsProtected bool
}

func (f *Function) Inspect() string {
	var out bytes.Buffer
	params := []string{}
	for _, p := range f.Parameters {
		params = append(params, p.String())
	}

	out.WriteString("spell(")
	out.WriteString(strings.Join(params, ", "))
	out.WriteString(") {\n")
	out.WriteString(f.Body.String())
	out.WriteString("\n}")
	return out.String()
}

func (f *Function) Type() ObjectType { return FUNCTION_OBJ }

type String struct {
	Value string

	// Lazily computed character view. Strings are indexed by character, not
	// byte; ASCII strings (the common case) keep O(1) byte indexing, others
	// build a rune slice once.
	kind  atomic.Int32 // 0 unknown, 1 ASCII, 2 multibyte
	runes atomic.Pointer[[]rune]
}

func (s *String) Type() ObjectType { return STRING_OBJ }
func (s *String) Inspect() string  { return s.Value }

func (s *String) isASCII() bool {
	switch s.kind.Load() {
	case 1:
		return true
	case 2:
		return false
	}
	ascii := true
	for i := 0; i < len(s.Value); i++ {
		if s.Value[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		s.kind.Store(1)
	} else {
		s.kind.Store(2)
	}
	return ascii
}

func (s *String) runeView() []rune {
	if r := s.runes.Load(); r != nil {
		return *r
	}
	r := []rune(s.Value)
	s.runes.Store(&r)
	return r
}

// Len is the length in characters.
func (s *String) Len() int {
	if s.isASCII() {
		return len(s.Value)
	}
	return len(s.runeView())
}

// CharAt returns the character at index i, 0 <= i < Len().
func (s *String) CharAt(i int) string {
	if s.isASCII() {
		return s.Value[i : i+1]
	}
	return string(s.runeView()[i])
}

// Substring returns characters [i, j), 0 <= i <= j <= Len().
func (s *String) Substring(i, j int) string {
	if s.isASCII() {
		return s.Value[i:j]
	}
	return string(s.runeView()[i:j])
}

type BuiltinFunction func(args ...Object) Object

type Builtin struct {
	Fn BuiltinFunction
}

func (b *Builtin) Type() ObjectType { return BUILTIN_OBJ }
func (b *Builtin) Inspect() string  { return "builtin function" }

type Array struct {
	Elements []Object
}

func (ao *Array) Type() ObjectType { return ARRAY_OBJ }
func (ao *Array) Inspect() string {
	var out bytes.Buffer
	elems := make([]string, 0, len(ao.Elements))
	for _, e := range ao.Elements {
		elems = append(elems, Repr(e))
	}
	out.WriteString("[")
	out.WriteString(strings.Join(elems, ", "))
	out.WriteString("]")
	return out.String()
}

type HashKey struct {
	Type  ObjectType
	Value uint64
}

func (b *Boolean) HashKey() HashKey {
	var value uint64
	if b.Value {
		value = 1
	} else {
		value = 0
	}
	return HashKey{Type: b.Type(), Value: value}
}

func (i *Integer) HashKey() HashKey {
	return HashKey{Type: i.Type(), Value: uint64(i.Value)}
}

func (s *String) HashKey() HashKey {
	h := fnv.New64a()
	h.Write([]byte(s.Value))
	return HashKey{Type: s.Type(), Value: h.Sum64()}
}

func (f *Float) HashKey() HashKey {
	// Integral floats hash like the equal integer, so m[1] and m[1.0] are the same key.
	if f.Value == math.Trunc(f.Value) && math.Abs(f.Value) < 1<<63 {
		return HashKey{Type: INTEGER_OBJ, Value: uint64(int64(f.Value))}
	}
	return HashKey{Type: f.Type(), Value: math.Float64bits(f.Value)}
}

type HashPair struct {
	Key   Object
	Value Object
}

// Hash is an insertion-ordered map. Pairs gives O(1) lookup; order records
// the sequence in which keys were first added through Set. Always add keys
// with Set and remove them with Delete so the two stay in step.
type Hash struct {
	Pairs map[HashKey]HashPair
	order []HashKey
}

func NewHash() *Hash {
	return &Hash{Pairs: make(map[HashKey]HashPair)}
}

// Set inserts or replaces a pair. Replacing keeps the key's original position.
func (h *Hash) Set(key HashKey, pair HashPair) {
	if h.Pairs == nil {
		h.Pairs = make(map[HashKey]HashPair)
	}
	if old, exists := h.Pairs[key]; exists {
		pair.Key = old.Key // like Python: {1: a, 1.0: b} keeps key 1, value b
	} else {
		h.order = append(h.order, key)
	}
	h.Pairs[key] = pair
}

// Delete removes a key, keeping the order of the remaining keys.
func (h *Hash) Delete(key HashKey) {
	if _, exists := h.Pairs[key]; !exists {
		return
	}
	delete(h.Pairs, key)
	if i := slices.Index(h.order, key); i >= 0 {
		h.order = slices.Delete(h.order, i, i+1)
	}
}

// OrderedPairs returns the pairs in insertion order. Keys written straight
// into Pairs (bypassing Set) follow, sorted, so iteration is deterministic.
func (h *Hash) OrderedPairs() []HashPair {
	out := make([]HashPair, 0, len(h.Pairs))
	if len(h.order) == len(h.Pairs) {
		for _, k := range h.order {
			out = append(out, h.Pairs[k])
		}
		return out
	}
	seen := make(map[HashKey]bool, len(h.order))
	for _, k := range h.order {
		if p, ok := h.Pairs[k]; ok && !seen[k] {
			seen[k] = true
			out = append(out, p)
		}
	}
	var rest []HashKey
	for k := range h.Pairs {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	slices.SortFunc(rest, func(a, b HashKey) int {
		if c := cmp.Compare(a.Type, b.Type); c != 0 {
			return c
		}
		return cmp.Compare(a.Value, b.Value)
	})
	for _, k := range rest {
		out = append(out, h.Pairs[k])
	}
	return out
}

func (h *Hash) Type() ObjectType { return MAP_OBJ }
func (h *Hash) Inspect() string {
	var out bytes.Buffer
	pairs := []string{}
	for _, pair := range h.OrderedPairs() {
		pairs = append(pairs, Repr(pair.Key)+": "+Repr(pair.Value))
	}
	out.WriteString("{")
	out.WriteString(strings.Join(pairs, ", "))
	out.WriteString("}")
	return out.String()
}

type Hashable interface {
	HashKey() HashKey
}

type Tuple struct {
	Elements []Object
}

func (t *Tuple) Type() ObjectType { return TUPLE_OBJ }
func (t *Tuple) Inspect() string {
	var out bytes.Buffer
	elems := []string{}
	for _, e := range t.Elements {
		elems = append(elems, Repr(e))
	}
	out.WriteString("(")
	out.WriteString(strings.Join(elems, ", "))
	if len(elems) == 1 {
		out.WriteString(",")
	}
	out.WriteString(")")
	return out.String()
}

// Update Object (object.go)
type Grimoire struct {
	Name       string
	Methods    map[string]*Function
	InitMethod *Function
	Inherits   *Grimoire
	Env        *Environment // Add environment to store the grimoire's scope
	IsArcane   bool
}

func (s *Grimoire) Type() ObjectType { return GRIMOIRE_OBJ }
func (s *Grimoire) Inspect() string {
	return fmt.Sprintf("<grimoire %s>", s.Name)
}

// Ensure Instance type implements Object
type Instance struct {
	Grimoire *Grimoire
	Env      *Environment
}

// NewInstance creates an instance of g. Its environment holds the instance's
// own fields and nothing else: it is not enclosed by any outer scope, so a
// global variable can never be read as obj.attr or mistaken for a field.
func NewInstance(g *Grimoire) *Instance {
	return &Instance{Grimoire: g, Env: NewEnclosedEnvironment(nil)}
}

func (i *Instance) Type() ObjectType { return INSTANCE_OBJ }

// Super represents a reference to the parent class for method calls
// Used for super.method() calls in inheritance hierarchies
type Super struct {
	Instance *Instance // The instance calling super
	Parent   *Grimoire // The parent grimoire to call methods on
}

func (s *Super) Type() ObjectType { return SUPER_OBJ }
func (s *Super) Inspect() string  { return "super" }

type Time struct {
	Value time.Time
}

func (ti *Time) Type() ObjectType { return TIME_OBJ }
func (ti *Time) Inspect() string {
	return ti.Value.Format(time.RFC3339)
}

type Duration struct {
	Value time.Duration
}

func (dur *Duration) Type() ObjectType { return DURATION_OBJ }
func (dur *Duration) Inspect() string {
	return dur.Value.String()
}

// CaughtError wraps an error that has been caught by an ensnare clause
// This prevents it from being treated as a propagatable error
type CaughtError struct {
	OriginalError Object
}

func (ce *CaughtError) Type() ObjectType { return CAUGHT_ERROR_OBJ }
func (ce *CaughtError) Inspect() string  { return ce.OriginalError.Inspect() }

// GetMessage returns the error message
func (ce *CaughtError) GetMessage() string {
	if errWithTrace, ok := ce.OriginalError.(*ErrorWithTrace); ok {
		if raw, ok := errWithTrace.CustomDetails["message"].(*String); ok {
			return raw.Value
		}
		return errWithTrace.Message
	}
	if customErr, ok := ce.OriginalError.(*CustomError); ok {
		return customErr.Message
	}
	if err, ok := ce.OriginalError.(*Error); ok {
		return err.Message
	}
	return ce.OriginalError.Inspect()
}
func (i *Instance) Inspect() string {
	// Special handling for primitive wrapper instances
	switch i.Grimoire.Name {
	case "Integer", "Float", "String", "Boolean":
		if value, ok := i.Env.Get("value"); ok {
			return value.Inspect()
		}
	case "Array":
		if elements, ok := i.Env.Get("elements"); ok {
			if arr, isArray := elements.(*Array); isArray {
				return arr.Inspect()
			}
		}
	}

	// Check if the instance has a to_string method
	if _, ok := i.Grimoire.Methods["to_string"]; ok {
		// We would need the evaluator to call this method properly
		// For now, fall through to default behavior
	}

	return fmt.Sprintf("<instance of %s>", i.Grimoire.Name)
}

// object/object.go

type Namespace struct {
	Env *Environment // Holds all exported members of the imported module
}

func (n *Namespace) Type() ObjectType { return NAMESPACE_OBJ }
func (n *Namespace) Inspect() string  { return "<namespace>" }

type Stop struct{}

func (s *Stop) Type() ObjectType { return STOP_OBJ }
func (s *Stop) Inspect() string  { return "stop" }

type Skip struct{}

func (s *Skip) Type() ObjectType { return SKIP_OBJ }
func (s *Skip) Inspect() string  { return "skip" }

var (
	STOP = &Stop{}
	SKIP = &Skip{}
)

// Goroutine represents a running goroutine in Carrion
type Goroutine struct {
	Name      string
	Done      chan bool
	Result    Object
	Error     Object
	IsRunning bool
	cleaned   bool // Track if cleanup has been performed
	doneOnce  sync.Once
}

// MarkDone signals completion by closing Done. Closing (not sending) means
// every waiter is released, however many times converge waits on it; the
// Once makes it safe to call from both the goroutine and Cleanup.
func (g *Goroutine) MarkDone() {
	if g.Done != nil {
		g.doneOnce.Do(func() { close(g.Done) })
	}
}

func (g *Goroutine) Type() ObjectType { return GOROUTINE_OBJ }
func (g *Goroutine) Inspect() string {
	if g.Name != "" {
		return fmt.Sprintf("goroutine(%s)", g.Name)
	}
	return "goroutine(anonymous)"
}

// Cleanup closes channels and releases resources when a goroutine finishes
func (g *Goroutine) Cleanup() {
	if g.cleaned {
		return // Already cleaned up
	}
	g.cleaned = true

	g.MarkDone()

	// Mark as not running
	g.IsRunning = false

	// Clear references to help GC
	g.Result = nil
	g.Error = nil
}

// IsCompleted checks if the goroutine has finished execution
func (g *Goroutine) IsCompleted() bool {
	if g.Done == nil {
		return true
	}

	select {
	case <-g.Done:
		return true
	default:
		return false
	}
}

// GoroutineManager manages all active goroutines
type GoroutineManager struct {
	mu               sync.RWMutex
	Goroutines       map[string]*Goroutine
	Anonymous        []*Goroutine
	MaxNamedSize     int  // Maximum number of named goroutines (0 = unlimited)
	MaxAnonymousSize int  // Maximum number of anonymous goroutines (0 = unlimited)
	AutoCleanup      bool // Whether to automatically clean up completed goroutines
}

func NewGoroutineManager() *GoroutineManager {
	return &GoroutineManager{
		Goroutines:       make(map[string]*Goroutine),
		Anonymous:        make([]*Goroutine, 0),
		MaxNamedSize:     0,    // Unlimited by default
		MaxAnonymousSize: 0,    // Unlimited by default
		AutoCleanup:      true, // Enable auto cleanup by default
	}
}

// NewGoroutineManagerWithLimits creates a new GoroutineManager with specified limits
func NewGoroutineManagerWithLimits(maxNamed, maxAnonymous int, autoCleanup bool) *GoroutineManager {
	return &GoroutineManager{
		Goroutines:       make(map[string]*Goroutine),
		Anonymous:        make([]*Goroutine, 0),
		MaxNamedSize:     maxNamed,
		MaxAnonymousSize: maxAnonymous,
		AutoCleanup:      autoCleanup,
	}
}

func (gm *GoroutineManager) Type() ObjectType { return GOROUTINE_MANAGER_OBJ }
func (gm *GoroutineManager) Inspect() string {
	gm.mu.RLock()
	defer gm.mu.RUnlock()
	return fmt.Sprintf("GoroutineManager(named: %d, anonymous: %d)",
		len(gm.Goroutines), len(gm.Anonymous))
}

// AddNamedGoroutine adds a named goroutine to the manager
func (gm *GoroutineManager) AddNamedGoroutine(name string, goroutine *Goroutine) error {
	gm.mu.Lock()
	defer gm.mu.Unlock()

	// Auto cleanup if enabled
	if gm.AutoCleanup {
		gm.cleanupCompletedLocked()
	}

	// Check size limits
	if gm.MaxNamedSize > 0 && len(gm.Goroutines) >= gm.MaxNamedSize {
		return fmt.Errorf("named goroutine limit reached: %d", gm.MaxNamedSize)
	}

	gm.Goroutines[name] = goroutine
	return nil
}

// AddAnonymousGoroutine adds an anonymous goroutine to the manager
func (gm *GoroutineManager) AddAnonymousGoroutine(goroutine *Goroutine) error {
	gm.mu.Lock()
	defer gm.mu.Unlock()

	// Auto cleanup if enabled
	if gm.AutoCleanup {
		gm.cleanupCompletedLocked()
	}

	// Check size limits
	if gm.MaxAnonymousSize > 0 && len(gm.Anonymous) >= gm.MaxAnonymousSize {
		return fmt.Errorf("anonymous goroutine limit reached: %d", gm.MaxAnonymousSize)
	}

	gm.Anonymous = append(gm.Anonymous, goroutine)
	return nil
}

// GetNamedGoroutine retrieves a named goroutine from the manager
func (gm *GoroutineManager) GetNamedGoroutine(name string) (*Goroutine, bool) {
	gm.mu.RLock()
	defer gm.mu.RUnlock()
	goroutine, exists := gm.Goroutines[name]
	return goroutine, exists
}

// RemoveNamedGoroutine removes a named goroutine from the manager
func (gm *GoroutineManager) RemoveNamedGoroutine(name string) {
	gm.mu.Lock()
	defer gm.mu.Unlock()
	delete(gm.Goroutines, name)
}

// GetAllNamedGoroutines returns a copy of all named goroutines
func (gm *GoroutineManager) GetAllNamedGoroutines() map[string]*Goroutine {
	gm.mu.RLock()
	defer gm.mu.RUnlock()
	result := make(map[string]*Goroutine, len(gm.Goroutines))
	maps.Copy(result, gm.Goroutines)
	return result
}

// GetAllAnonymousGoroutines returns a copy of all anonymous goroutines
func (gm *GoroutineManager) GetAllAnonymousGoroutines() []*Goroutine {
	gm.mu.RLock()
	defer gm.mu.RUnlock()
	result := make([]*Goroutine, len(gm.Anonymous))
	copy(result, gm.Anonymous)
	return result
}

// ClearAll removes all goroutines from the manager
func (gm *GoroutineManager) ClearAll() {
	gm.mu.Lock()
	defer gm.mu.Unlock()

	// Cleanup all named goroutines
	for _, goroutine := range gm.Goroutines {
		goroutine.Cleanup()
	}

	// Cleanup all anonymous goroutines
	for _, goroutine := range gm.Anonymous {
		goroutine.Cleanup()
	}

	gm.Goroutines = make(map[string]*Goroutine)
	gm.Anonymous = make([]*Goroutine, 0)
}

// CleanupCompletedGoroutines removes and cleans up all completed goroutines
func (gm *GoroutineManager) CleanupCompletedGoroutines() {
	gm.mu.Lock()
	defer gm.mu.Unlock()
	gm.cleanupCompletedLocked()
}

// cleanupCompletedLocked performs cleanup without acquiring the lock (internal use)
func (gm *GoroutineManager) cleanupCompletedLocked() {
	// Clean up completed named goroutines
	for name, goroutine := range gm.Goroutines {
		if goroutine.IsCompleted() {
			goroutine.Cleanup()
			delete(gm.Goroutines, name)
		}
	}

	// Clean up completed anonymous goroutines
	newAnonymous := make([]*Goroutine, 0)
	for _, goroutine := range gm.Anonymous {
		if goroutine.IsCompleted() {
			goroutine.Cleanup()
		} else {
			newAnonymous = append(newAnonymous, goroutine)
		}
	}
	gm.Anonymous = newAnonymous
}

// RemoveAndCleanupNamed removes a named goroutine and performs cleanup
func (gm *GoroutineManager) RemoveAndCleanupNamed(name string) {
	gm.mu.Lock()
	defer gm.mu.Unlock()

	if goroutine, exists := gm.Goroutines[name]; exists {
		goroutine.Cleanup()
		delete(gm.Goroutines, name)
	}
}

// GetCompletedCount returns the number of completed goroutines
func (gm *GoroutineManager) GetCompletedCount() (namedCompleted, anonymousCompleted int) {
	gm.mu.RLock()
	defer gm.mu.RUnlock()

	for _, goroutine := range gm.Goroutines {
		if goroutine.IsCompleted() {
			namedCompleted++
		}
	}

	for _, goroutine := range gm.Anonymous {
		if goroutine.IsCompleted() {
			anonymousCompleted++
		}
	}

	return namedCompleted, anonymousCompleted
}

// SetMaxLimits updates the maximum size limits for both collections
func (gm *GoroutineManager) SetMaxLimits(maxNamed, maxAnonymous int) {
	gm.mu.Lock()
	defer gm.mu.Unlock()
	gm.MaxNamedSize = maxNamed
	gm.MaxAnonymousSize = maxAnonymous
}

// SetAutoCleanup enables or disables automatic cleanup of completed goroutines
func (gm *GoroutineManager) SetAutoCleanup(enabled bool) {
	gm.mu.Lock()
	defer gm.mu.Unlock()
	gm.AutoCleanup = enabled
}

// GetLimits returns the current size limits and auto-cleanup setting
func (gm *GoroutineManager) GetLimits() (maxNamed, maxAnonymous int, autoCleanup bool) {
	gm.mu.RLock()
	defer gm.mu.RUnlock()
	return gm.MaxNamedSize, gm.MaxAnonymousSize, gm.AutoCleanup
}

// GetCapacityInfo returns current usage and capacity information
func (gm *GoroutineManager) GetCapacityInfo() (namedCount, namedMax, anonymousCount, anonymousMax int) {
	gm.mu.RLock()
	defer gm.mu.RUnlock()
	return len(gm.Goroutines), gm.MaxNamedSize, len(gm.Anonymous), gm.MaxAnonymousSize
}

// IsAtCapacity checks if either collection is at its maximum capacity
func (gm *GoroutineManager) IsAtCapacity() (namedAtCapacity, anonymousAtCapacity bool) {
	gm.mu.RLock()
	defer gm.mu.RUnlock()

	namedAtCapacity = gm.MaxNamedSize > 0 && len(gm.Goroutines) >= gm.MaxNamedSize
	anonymousAtCapacity = gm.MaxAnonymousSize > 0 && len(gm.Anonymous) >= gm.MaxAnonymousSize

	return namedAtCapacity, anonymousAtCapacity
}

// Reset completely resets the manager to a fresh state
func (gm *GoroutineManager) Reset() {
	gm.mu.Lock()
	defer gm.mu.Unlock()
	gm.Goroutines = make(map[string]*Goroutine)
	gm.Anonymous = make([]*Goroutine, 0)
}

// Repr renders a value as it appears inside a container: strings are quoted
// so that ["1", 1] and [1, 1] print differently. Everything else uses Inspect.
func Repr(obj Object) string {
	if s, ok := obj.(*String); ok {
		quote := "'" // Python's choice: single quotes unless only they appear
		if strings.Contains(s.Value, "'") && !strings.Contains(s.Value, `"`) {
			quote = `"`
		}
		return quote + reprEscaper(quote).Replace(s.Value) + quote
	}
	return obj.Inspect()
}

func reprEscaper(quote string) *strings.Replacer {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\r", `\r`, "\t", `\t`, quote, `\`+quote)
}

const LOCK_OBJ = "Lock"

// Lock is a mutual-exclusion lock for diverge blocks. It is a one-slot
// channel rather than a sync.Mutex because releasing an unheld sync.Mutex is
// a fatal, unrecoverable runtime error; here it is an ordinary error.
type Lock struct {
	slot chan struct{}
}

func NewLock() *Lock { return &Lock{slot: make(chan struct{}, 1)} }

func (l *Lock) Type() ObjectType { return LOCK_OBJ }
func (l *Lock) Inspect() string  { return "<Lock>" }

// Acquire takes the lock and reports whether it did. A negative timeout
// waits as long as it takes; zero does not wait at all.
func (l *Lock) Acquire(timeout time.Duration) bool {
	if timeout < 0 {
		l.slot <- struct{}{}
		return true
	}
	select {
	case l.slot <- struct{}{}:
		return true
	default:
	}
	if timeout == 0 {
		return false
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case l.slot <- struct{}{}:
		return true
	case <-t.C:
		return false
	}
}

// Locked reports whether the lock is currently held.
func (l *Lock) Locked() bool { return len(l.slot) == 1 }

// Release frees the lock. It reports false if the lock was not held.
func (l *Lock) Release() bool {
	select {
	case <-l.slot:
		return true
	default:
		return false
	}
}

const RANGE_OBJ = "RANGE"

// Range is the lazy integer sequence returned by range(): its length,
// items and membership are computed, never stored.
type Range struct {
	Start, Stop, Step int64 // Step is never zero
}

func (r *Range) Type() ObjectType { return RANGE_OBJ }
func (r *Range) Inspect() string {
	if r.Step == 1 {
		return fmt.Sprintf("range(%d, %d)", r.Start, r.Stop)
	}
	return fmt.Sprintf("range(%d, %d, %d)", r.Start, r.Stop, r.Step)
}

// Len is the number of items. The span is computed in uint64 so ranges
// near the int64 limits do not overflow.
func (r *Range) Len() int64 {
	var span, step uint64
	switch {
	case r.Step > 0 && r.Start < r.Stop:
		span, step = uint64(r.Stop)-uint64(r.Start), uint64(r.Step)
	case r.Step < 0 && r.Start > r.Stop:
		span, step = uint64(r.Start)-uint64(r.Stop), -uint64(r.Step)
	default:
		return 0
	}
	if n := (span-1)/step + 1; n <= math.MaxInt64 {
		return int64(n)
	}
	return math.MaxInt64
}

// At is the i-th item, for 0 <= i < Len().
func (r *Range) At(i int64) int64 { return r.Start + i*r.Step }

// Contains reports whether v is one of the items, in constant time.
func (r *Range) Contains(v int64) bool {
	if r.Step > 0 && (v < r.Start || v >= r.Stop) || r.Step < 0 && (v > r.Start || v <= r.Stop) {
		return false
	}
	return (v-r.Start)%r.Step == 0
}
