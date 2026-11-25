//go:build !darwin

package secrets

type unsupported struct{}

func platformStore() Store { return unsupported{} }

func (unsupported) Get(string) (string, error) { return "", ErrUnsupported }
func (unsupported) Set(string, string) error   { return ErrUnsupported }
func (unsupported) Delete(string) error        { return ErrUnsupported }
