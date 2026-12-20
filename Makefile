VERSION ?= 1.8.0

.PHONY: test check build

test:
	go test ./...
	go vet ./...
	node --check frontend/app.js
	bash -n single/run.sh

check: test
	git diff --check

build:
	docker build --network host -t speak:$(VERSION) .
