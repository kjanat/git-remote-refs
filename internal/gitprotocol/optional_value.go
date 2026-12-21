package gitprotocol

type OptionalValue[T any] struct {
	value   T
	present bool
}

func SomeValue[T any](value T) OptionalValue[T] {
	return OptionalValue[T]{value: value, present: true}
}

func (o OptionalValue[T]) Get() (T, bool) { return o.value, o.present }

func (o OptionalValue[T]) IsPresent() bool { return o.present }
