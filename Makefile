.PHONY: go drawing page

go:
	test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	CGO_ENABLED=0 go vet ./...
	CGO_ENABLED=0 go test $(TESTFLAGS) ./...

# The reference workflows are drawn as the personal ones of a temporary home.
draw = home=$$(mktemp -d) && mkdir $$home/.lgtm && cp -r skills/setup-lgtm/workflows $$home/.lgtm/ && \
	go build -o $$home/lgtm ./cmd/lgtm && HOME=$$home XDG_DATA_HOME=$$home/data $$home/lgtm workflow draw task

drawing:
	$(draw) --format svg --theme dark > docs/workflow-dark.svg
	$(draw) --format svg --theme light > docs/workflow-light.svg

page:
	mkdir -p dist/page
	$(draw) > dist/page/index.html
