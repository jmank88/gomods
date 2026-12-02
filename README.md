# gomods

CLI tool to execute a command on every go module in the tree, ordered by local `replace` dependencies.

## Install

```shell
go install github.com/jmank88/gomods@latest
```

## Usage

```
$ gomods --help
Usage of gomods:
  -c    command: command string execution with 'sh -c' prefix
  -f    force: continue execution even if dependencies failed
  -go
        go: execute with 'go' prefix
  -p int
        parallelism: max concurrent commands (default GOMAXPROCS)
  -s string
        skip: comma separated list of paths to skip
  -u    unordered: execute without waiting for dependencies
  -v    verbose: detailed logs
  -w    without: without 'go mod' prefix
```

## Notes

- By default (without `-u`), `gomods` inspects local `replace` directives in each `go.mod` and waits for local dependencies to finish before executing dependents.
- `-c` accepts a single command string argument (e.g. `gomods -c 'go mod tidy && go test ./...'`).

## w/ go mod
```shell
$ gomods download
$ gomods tidy
$ gomods graph
```

## w/o go mod
```shell
$ gomods -w go generate ./...
$ gomods -w go test ./...
$ gomods -w cat go.mod
```

## w/ go
```shell
$ gomods -go generate ./...
$ gomods -go build ./...
$ gomods -go list ./...
$ gomods -go test ./...
```
