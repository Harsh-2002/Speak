VERSION ?= 1.7.4

.PHONY: test check build build-base

test:
	cd ui && go test ./... && go vet ./...
	node --check ui/static/app.js
	bash -n single/run.sh

check: test
	git diff --check

build:
	docker build --network host -t l3b/stt:$(VERSION) -f Dockerfile.single .

build-base:
	docker build --network host -t l3b/asr:0.8.57-2 -f Dockerfile /data/apps/asr/build
