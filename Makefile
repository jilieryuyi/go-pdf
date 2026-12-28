.PHONY: test race race-main vet fmt check

test:
	go test ./...

race:
	go test -race ./...

race-main:
	sh scripts/test-main-race.sh

vet:
	go vet ./...

fmt:
	gofmt -w $$(find . -name '*.go' -not -path './vendor/*')

check: test vet
