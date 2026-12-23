.PHONY: go drawing page

go:
	test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	CGO_ENABLED=0 go vet ./...
	CGO_ENABLED=0 go test $(TESTFLAGS) ./...

# The reference workflows are drawn as the personal ones of a temporary home, from inside it: the repository's own workflows come first in the repository.
draw = home=$$(mktemp -d) && mkdir $$home/.lgtm && cp -r skills/setup-lgtm/workflows $$home/.lgtm/ && \
	go build -o $$home/lgtm ./cmd/lgtm && cd $$home && HOME=$$home XDG_DATA_HOME=$$home/data $$home/lgtm workflow draw task

drawing:
	$(draw) --format svg --theme dark > $(CURDIR)/docs/workflow-dark.svg
	$(draw) --format svg --theme light > $(CURDIR)/docs/workflow-light.svg

page:
	mkdir -p dist/page
	$(draw) > $(CURDIR)/dist/page/index.html
