---
title: "Missing, null, or zero in Go JSON: how to tell whether a field was sent"
short: Missing, null, or zero
description: How to tell a missing JSON field from null and from a zero value in Go. The bug a plain field hides, why null behaves differently in encoding/json and encoding/json/v2, when a pointer is enough, checking required fields, sending a zero with omitzero, one small type that reads and writes all three states for PATCH requests, and the mistakes.
card: A missing field, a null, and a zero look the same once Go has decoded them. How to tell them apart, and send them.
group: Calling APIs
chapters: 3, 7, 10
stage: all
level: intermediate
date: 2026-12-20
weight: 35
stdlib: covers JSON in chapter 26, including fields that may be absent or `null`, with `encoding/json`, `encoding/json/v2`, and `jsontext`.
---

An agent asks a server which tools it offers, and the server describes one of them:

```json
{"name": "delete_branch"}
```

The agent decodes that and decides whether to ask a person before running the tool:

```go
var tool struct {
	Name        string `json:"name"`
	Destructive bool   `json:"destructiveHint"`
}
if err := json.Unmarshal(data, &tool); err != nil {
	return err
}
if !tool.Destructive {
	run(tool.Name) // no need to ask
}
```

It deletes the branch without asking.
The server never said the tool was safe.
It left the field out, and Go filled in `false`.

In [MCP](/build/mcp/), the protocol this example comes from, a tool with no `destructiveHint` has to be treated as destructive.
Missing and `false` mean opposite things, and a plain `bool` can't tell them apart.

This page shows how to tell a missing field from `null` and from a zero value, how to send each one, and where Go's two JSON packages disagree.

## What Go keeps

Here is one field decoded into three Go types.
Both `encoding/json` and [`encoding/json/v2`](/go/json-v2/) give these results:

| Input | `bool` | `*bool` | `jsontext.Value` |
| --- | --- | --- | --- |
| `{}` | `false` | `nil` | `nil` |
| `{"on": null}` | `false` | `nil` | `null` |
| `{"on": false}` | `false` | pointer to `false` | `false` |

A plain field loses the difference.
A pointer tells you whether there was a value.
`jsontext.Value`, which keeps the raw JSON, tells you everything, but you have to decode it yourself.

## The same null, two results

That table starts from an empty struct.
Put a default in the field first, and the two packages disagree about `null`:

```go
cfg := Config{MaxTurns: 20}
err := json.Unmarshal(data, &cfg)
```

| Input | `encoding/json` | `encoding/json/v2` |
| --- | --- | --- |
| `{}` | 20 | 20 |
| `{"max_turns": 0}` | 0 | 0 |
| `{"max_turns": null}` | **20** | **0** |

`encoding/json` ignores a `null` sent to a number, a string, or a bool.
v2 sets the field to zero.
Both are documented, and neither reports an error, so a program that moves to v2 can lose its defaults without a failing build or a log line.
If your input can hold `null`, write a test for it before you switch.

Setting the default first is still the simplest answer when a missing field should mean something other than zero.
It needs no pointer and no extra type.

## A pointer, when you need to know

When the code has to act on "nobody said", use a pointer.
This is how the agent in the [companion repository](https://github.com/blackwell-systems/go-agents-book-code) reads those hints:

```go include=ch10/mcp/protocol.go lines=76..84
```

Now `nil` means the server didn't say, and the check that went wrong above becomes:

```go
if tool.Destructive != nil && !*tool.Destructive {
	run(tool.Name) // the server said it is safe
}
```

Always check for `nil` first, since reading through a nil pointer panics.
And a hint is only the server's word: the agent acts on one only when the server is trusted.

## Required fields

Neither package can mark a field as required.
If a caller leaves out `path`, decoding succeeds and your code gets an empty string.
A pointer makes the check short:

```go
var in struct {
	Path *string `json:"path"`
}
if err := json.Unmarshal(data, &in); err != nil {
	return err
}
if in.Path == nil {
	return errors.New(`missing required field "path"`)
}
```

This treats `null` as missing too, which is right for a required field.
Name the field in the error.
When the caller is a model, that message is what it reads before it tries again.
The companion code does the same check for every tool from the tool's schema, in [`registry.go`](code:ch07/agent/registry.go).

## Sending a zero on purpose

The same problem exists in the other direction.
A model's temperature of 0 asks for the least random reply, while leaving it out asks for the provider's default.
The request's field is a pointer, so it can say either:

```go include=ch06/openrouter/wire.go lines=22..22
```

`omitzero` leaves out a `nil` pointer and sends a pointer to 0.
Since Go 1.26, `new(0.0)` makes that pointer in one step.

Be careful with `omitempty` here.
In v2 it leaves out anything that would be written as `null`, `""`, `[]`, or `{}`, so a pointer to an empty string is dropped.
`encoding/json` sends it.
`omitzero` sends it in both.

## All three: an update request

In a request that changes a record, all three usually mean something:

- `{}`: leave the due date alone
- `{"due": null}`: clear it
- `{"due": "Friday"}`: set it

A pointer is `nil` for the first two, so it can't tell "leave it" from "clear it".
This type can, and it can send all three as well:

```go
package main

import (
	"encoding/json"
	"fmt"
)

// Field is a JSON field that remembers how it arrived.
type Field[T any] struct {
	Sent  bool // the field was in the input
	Null  bool // its value was null
	Value T
}

func (f *Field[T]) UnmarshalJSON(data []byte) error {
	next := Field[T]{Sent: true, Null: string(data) == "null"}
	if err := json.Unmarshal(data, &next.Value); err != nil {
		return err
	}
	*f = next
	return nil
}

func (f Field[T]) MarshalJSON() ([]byte, error) {
	if f.Null {
		return []byte("null"), nil
	}
	return json.Marshal(f.Value)
}

type Update struct {
	Due Field[string] `json:"due,omitzero"`
}

func main() {
	for _, in := range []string{
		`{}`, `{"due":null}`, `{"due":"Friday"}`,
	} {
		var u Update
		if err := json.Unmarshal([]byte(in), &u); err != nil {
			fmt.Println(err)
			return
		}
		action := "set it to " + u.Due.Value
		if !u.Due.Sent {
			action = "leave it alone"
		} else if u.Due.Null {
			action = "clear it"
		}
		out, err := json.Marshal(u)
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Printf("%-18s %-18s %s\n", in, action, out)
	}
}
```

```text
{}                 leave it alone     {}
{"due":null}       clear it           {"due":null}
{"due":"Friday"}   set it to Friday   {"due":"Friday"}
```

The last column is the value encoded again: each one comes out as it went in.

It works because of two rules.
The decoder calls `UnmarshalJSON` only for a field that is in the input, so `Sent` stays `false` for a missing one.
A field that was never sent is therefore still its type's zero value, and `omitzero` leaves it out again.

The same type works with `encoding/json/v2`, which calls the same methods.
With `encoding/json`, `omitzero` needs Go 1.24 or later.

## Which one to use

| You need to know | Use |
| --- | --- |
| nothing more; zero is a fine default | a plain field |
| a default other than zero | a plain field, set before decoding |
| whether there was a value | a pointer |
| whether it was missing or `null` | a type such as `Field` |

Start at the top, and go down only when you have to.
Each step adds a check to all the code that reads the field.

## Mistakes to avoid

- **A plain `bool` where missing doesn't mean no.** A field nobody sent reads as `false`. Use a pointer.
- **Assuming `null` keeps your default.** It does in `encoding/json`, and it doesn't in v2.
- **`omitempty` on a pointer to a string.** v2 drops a pointer to `""`. Use `omitzero`.
- **Expecting an error for a missing field.** There isn't one. Check required fields yourself.
- **Decoding into a struct you already used.** A field the new input leaves out keeps its old value. Declare the variable inside the loop.

## Try it

Save the program above as `main.go` in a new directory, run `go mod init demo`, and run `go run .`.

1. Change `Field[string]` to `*string`, fix the code that reads it, and see which two inputs you can no longer tell apart.
2. Change `omitzero` to `omitempty` and run it again. The first line now sends `{"due":""}`, which would overwrite a due date nobody mentioned.
3. With Go 1.27, change the import to `encoding/json/v2`. The output stays the same.
