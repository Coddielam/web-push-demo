.PHONY: keys api web test

keys:
	cd backend && go run ./cmd/vapidgen

api:
	cd backend && go run ./cmd/server

web:
	cd frontend && npm run dev

test:
	cd backend && go test -race ./...
	cd frontend && npm run lint && npm run build
