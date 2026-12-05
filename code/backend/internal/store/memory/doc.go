// Package memory has in-memory stores for development and tests. They follow
// the same rules as the database stores: scope checks, version checks,
// uniqueness and TTL expiry. internal/store/storetest checks that they do.
// Data is lost when the process exits.
package memory
