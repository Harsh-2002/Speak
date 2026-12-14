VERSION ?= 1.7.4

.PHONY: test check build

test:
	cd ui && go test ./... && go vet ./...
	node --check ui/static/app.js
	bash -n single/run.sh

check: test
	git diff --check

build:
	docker build --network host -t speak:$(VERSION) .
