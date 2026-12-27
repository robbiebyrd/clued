package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Each is Do for a result that is a long list: it decodes the elements one
// after the other as they arrive and gives each to fn with its size in bytes,
// so that the answer is never held whole. With a key the list is that field of
// the result, whose other fields are skipped. The time limit covers the calls
// of fn too. An error of fn ends the request and is returned as it is.
func Each[T any](ctx context.Context, c *Client, method, path string, in any, key string, fn func(v T, size int) error) error {
	return c.do(ctx, method, path, nil, in, nil, func(body io.Reader) error {
		var ofFn error
		err := eachResult(json.NewDecoder(body), key, func(v T, size int) error {
			ofFn = fn(v, size)
			return ofFn
		})
		if err == nil || ofFn != nil {
			return err
		}
		return fmt.Errorf("remote: %s %s: decoding result: %w", method, path, err)
	})
}

func eachResult[T any](dec *json.Decoder, key string, fn func(v T, size int) error) error {
	list := func() error { return elements(dec, fn) }
	result := list
	if key != "" {
		result = func() error {
			return fields(dec, func(name string) error {
				if name == key {
					return list()
				}
				return skip(dec)
			})
		}
	}
	ok := false
	err := fields(dec, func(name string) error {
		switch name {
		case "ok":
			return dec.Decode(&ok)
		case "result":
			return result()
		}
		return skip(dec)
	})
	if err == nil && !ok {
		return errors.New("the answer is not ok")
	}
	return err
}

// fields calls fn with the name of each field of an object, to read its value.
// A null has none.
func fields(dec *json.Decoder, fn func(name string) error) error {
	if null, err := open(dec, '{'); err != nil || null {
		return err
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return err
		}
		if err := fn(name.(string)); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

func elements[T any](dec *json.Decoder, fn func(v T, size int) error) error {
	if null, err := open(dec, '['); err != nil || null {
		return err
	}
	for dec.More() {
		var v T
		before := dec.InputOffset()
		if err := dec.Decode(&v); err != nil {
			return err
		}
		if err := fn(v, int(dec.InputOffset()-before)); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

func open(dec *json.Decoder, delim json.Delim) (null bool, err error) {
	t, err := dec.Token()
	if err != nil || t == nil {
		return err == nil, err
	}
	if t != delim {
		return false, fmt.Errorf("%v where %v was expected", t, delim)
	}
	return false, nil
}

// skip reads over one value without holding it.
func skip(dec *json.Decoder) error {
	for depth := 0; ; {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}
