# ynab-go

<!-- aaronellington/stencil -->
[![Go](https://github.com/aaronellington/ynab-go/actions/workflows/main.yml/badge.svg)](https://github.com/aaronellington/ynab-go/actions/workflows/main.yml) [![Go Reference](https://pkg.go.dev/badge/github.com/aaronellington/ynab-go.svg)](https://pkg.go.dev/github.com/aaronellington/ynab-go) [![Go Report Card](https://goreportcard.com/badge/github.com/aaronellington/ynab-go)](https://goreportcard.com/report/github.com/aaronellington/ynab-go)
<!-- aaronellington/stencil -->

![ynab-go logo](./ops/images/ynab-go.png)

YNAB API client library for Go.

## Getting Started

### Important Links
- [YNAB API Documentation](https://api.ynab.com/)


### Install

```shell
go get github.com/aaronellington/ynab-go
```

## CLI

A command line client is included in the module root.

### Install

```shell
go install github.com/aaronellington/ynab-go@latest
```

### Usage

Provide a [personal access token](https://app.ynab.com/settings/developer) via
the `--token` flag or the `YNAB_TOKEN` environment variable. Responses are
printed as JSON.

```shell
export YNAB_TOKEN="your-access-token"

ynab user
ynab budgets list
ynab budgets get <budget-id>
ynab accounts list <budget-id>
ynab transactions list <budget-id>
```

Run `ynab --help` to see all available commands.
