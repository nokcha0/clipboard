//go:build js && wasm

package main

import (
	"encoding/json"
	"syscall/js"
)

var (
	browser   = js.Global()
	document  = browser.Get("document")
	platform  = browser.Get("clipboardPlatform")
	vault     = platform.Get("vault")
	asset     = platform.Get("attachments")
	store     = platform.Get("store")
	undefined = js.Undefined()
)

func node(id string) js.Value { return document.Call("getElementById", id) }

func element(tag, class, text string) js.Value {
	e := document.Call("createElement", tag)
	e.Set("className", class)
	e.Set("textContent", text)
	return e
}

func field(form js.Value, name string) js.Value {
	return form.Get("elements").Call("namedItem", name)
}

func listen(node js.Value, name string, handle func(event js.Value)) js.Func {
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		handle(args[0])
		return nil
	})
	node.Call("addEventListener", name, cb)
	return cb
}

type browserError struct {
	name       string
	text       string
	retryAfter int
}

func (e browserError) Error() string { return e.text }

func isError(err error, name string) bool {
	e, ok := err.(browserError)
	return ok && e.name == name
}

// Await is called on a goroutine, leaving the browser free to settle the Promise.
func await(promise js.Value) (js.Value, error) {
	type result struct {
		value js.Value
		err   error
	}
	done := make(chan result, 1)
	ok := js.FuncOf(func(_ js.Value, args []js.Value) any {
		done <- result{value: args[0]}
		return nil
	})
	fail := js.FuncOf(func(_ js.Value, args []js.Value) any {
		e := args[0]
		err := browserError{name: e.Get("name").String(), text: e.Get("message").String()}
		if seconds := e.Get("retryAfter"); seconds.Type() == js.TypeNumber {
			err.retryAfter = seconds.Int()
		}
		done <- result{err: err}
		return nil
	})
	defer ok.Release()
	defer fail.Release()
	promise.Call("then", ok, fail)
	settled := <-done
	return settled.value, settled.err
}

func promise(action func() (js.Value, error)) js.Value {
	exec := js.FuncOf(func(_ js.Value, args []js.Value) any {
		go func() {
			value, err := action()
			if err != nil {
				args[1].Invoke(browser.Get("Error").New(err.Error()))
			} else {
				args[0].Invoke(value)
			}
		}()
		return nil
	})
	defer exec.Release()
	return browser.Get("Promise").New(exec)
}

func jsJSON(value any) js.Value {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return browser.Get("JSON").Call("parse", string(data))
}
