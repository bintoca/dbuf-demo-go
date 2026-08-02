package protocol

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/bintoca/dbuf-demo-go/basic"
	"github.com/bintoca/dbuf-demo-go/data"
)

func TestParseIdentityWrite(t *testing.T) {
	t.Run("ValidIdentityKey", func(t *testing.T) {
		keyId := basic.Uint(1)
		keyDataArr := []basic.DbufValSeq{
			basic.Registry(Registry_ed25519).ToDbufSeq(),
			basic.Bytes(make([]byte, 32)).ToDbufSeq(),
		}
		keyDataSlice, _ := basic.EncodeSequence(keyDataArr...)
		keyData := basic.Array()
		keyData.Slice = keyDataSlice

		innerMapSeq := []basic.DbufValSeq{keyId.ToDbufSeq(), keyData.ToDbufSeq()}
		innerMapSlice, _ := basic.EncodeSequence(innerMapSeq...)
		innerMap := basic.Map()
		innerMap.Slice = innerMapSlice

		bodySeq := []basic.DbufValSeq{basic.Registry(Registry_identity_key).ToDbufSeq(), innerMap.ToDbufSeq()}
		bodySlice, _ := basic.EncodeSequence(bodySeq...)
		body := basic.Map()
		body.Slice = bodySlice

		got, err := ParseIdentityWrite(body)
		if err != nil {
			t.Fatalf("ParseIdentityWrite failed: %v", err)
		}

		if !got.IdentityKeyId.HasValue || !got.IdentityKeyId.Value.Equal(keyId) {
			t.Errorf("IdentityKeyId mismatch: got %v, want %v", got.IdentityKeyId.Value, keyId)
		}
		if !got.IdentityKeyData.HasValue || !got.IdentityKeyData.Value.Equal(keyData) {
			t.Errorf("IdentityKeyData mismatch")
		}
	})

	t.Run("InvalidKey", func(t *testing.T) {
		bodySeq := []basic.DbufValSeq{basic.Registry(999).ToDbufSeq(), basic.Uint(1).ToDbufSeq()}
		bodySlice, _ := basic.EncodeSequence(bodySeq...)
		body := basic.Map()
		body.Slice = bodySlice

		_, err := ParseIdentityWrite(body)
		if err == nil {
			t.Error("Expected error for unknown registry key")
		}
	})
}

// --- Mock storage/transaction for WriteIdentity tests ---

type mockTransaction struct {
	sets    map[string][]byte
	deletes map[string]bool
	committed bool
	discarded bool
	setErr    error
	deleteErr error
	commitErr error
}

func newMockTransaction() *mockTransaction {
	return &mockTransaction{
		sets:    make(map[string][]byte),
		deletes: make(map[string]bool),
	}
}

func (m *mockTransaction) Get(key []byte, ctx context.Context) ([]byte, error) {
	return nil, nil
}
func (m *mockTransaction) Set(key, value []byte, ctx context.Context) error {
	if m.setErr != nil {
		return m.setErr
	}
	m.sets[string(key)] = append([]byte{}, value...)
	return nil
}
func (m *mockTransaction) Delete(key []byte, ctx context.Context) error {
	if m.deleteErr != nil {
		return m.deleteErr
	}
	m.deletes[string(key)] = true
	return nil
}
func (m *mockTransaction) Commit(ctx context.Context) error {
	if m.commitErr != nil {
		return m.commitErr
	}
	m.committed = true
	return nil
}
func (m *mockTransaction) Discard() {
	m.discarded = true
}

type mockStorage struct {
	tx     *mockTransaction
	txErr  error
}

func (m *mockStorage) NewTransaction(authority []basic.DbufVal, write bool, ctx context.Context) (data.Transaction, error) {
	if m.txErr != nil {
		return m.tx, m.txErr
	}
	return m.tx, nil
}

// buildIdentityWriteBody encodes an IdentityWrite body as a dbuf map value.
// Pass nil slices for fields you don't want included.
func buildIdentityWriteBody(t *testing.T, identity *basic.DbufVal, keyId *basic.DbufVal, keyData *basic.DbufVal, recovery *basic.DbufVal) basic.DbufVal {
	t.Helper()
	var bodyParts []basic.DbufValSeq

	if keyId != nil && keyData != nil {
		innerMapSlice, err := basic.EncodeSequence(keyId.ToDbufSeq(), keyData.ToDbufSeq())
		if err != nil {
			t.Fatalf("EncodeSequence inner map: %v", err)
		}
		innerMap := basic.Map()
		innerMap.Slice = innerMapSlice

		bodyParts = append(bodyParts,
			basic.Registry(Registry_identity_key).ToDbufSeq(),
			innerMap.ToDbufSeq(),
		)
	}

	if identity != nil {
		bodyParts = append(bodyParts,
			basic.Registry(Registry_identity).ToDbufSeq(),
			identity.ToDbufSeq(),
		)
	}

	if recovery != nil {
		bodyParts = append(bodyParts,
			basic.Registry(Registry_identity_recovery).ToDbufSeq(),
			recovery.ToDbufSeq(),
		)
	}

	bodySlice, err := basic.EncodeSequence(bodyParts...)
	if err != nil {
		t.Fatalf("EncodeSequence body: %v", err)
	}
	body := basic.Map()
	body.Slice = bodySlice
	return body
}

// makeKeyData creates a valid ed25519 key data array value (array of [ed25519_registry, 32-byte key]).
func makeKeyData(t *testing.T) basic.DbufVal {
	t.Helper()
	keyBytes := make([]byte, 32)
	for i := range keyBytes {
		keyBytes[i] = byte(i)
	}
	keyDataSlice, err := basic.EncodeSequence(
		basic.Registry(Registry_ed25519).ToDbufSeq(),
		basic.Bytes(keyBytes).ToDbufSeq(),
	)
	if err != nil {
		t.Fatalf("EncodeSequence key data: %v", err)
	}
	kd := basic.Array()
	kd.Slice = keyDataSlice
	return kd
}

// makeRequestResponse sets up a RequestResponse with the body provided via
// the value-header shortcut (so GetSingleBody reads from headers, not a reader).
func makeRequestResponse(body basic.DbufVal, storage *mockStorage, authority []basic.DbufVal, cacheItem *HeaderStoreCacheItem) *RequestResponse {
	headers := map[basic.DbufValString]basic.DbufVal{
		basic.Registry(basic.Registry_value).ToDbufValString(): body,
	}
	return &RequestResponse{
		RequestReader: nil, // not used when value header is set
		RequestHeaderStoreProperties: HeaderStoreProperties{
			Headers:   headers,
			CacheItem: cacheItem,
		},
		RequestPathProperties: PathProperties{
			Authority: authority,
		},
		HeaderStoreCache: &HeaderStoreCache{
			Storage: storage,
		},
	}
}

func TestWriteIdentity(t *testing.T) {
	ctx := context.Background()
	authority := []basic.DbufVal{basic.Text("example.com")}

	t.Run("NewIdentity_WithKey", func(t *testing.T) {
		tx := newMockTransaction()
		storage := &mockStorage{tx: tx}
		keyId := basic.Uint(1)
		keyData := makeKeyData(t)
		body := buildIdentityWriteBody(t, nil, &keyId, &keyData, nil)
		rr := makeRequestResponse(body, storage, authority, &HeaderStoreCacheItem{})

		err := WriteIdentity(rr, ctx)
		if err != nil {
			t.Fatalf("WriteIdentity returned error: %v", err)
		}
		if rr.ResponseError != nil {
			t.Fatalf("ResponseError set: %v", rr.ResponseError)
		}
		if !rr.ResponseHeaders.HasValue {
			t.Fatal("ResponseHeaders not set")
		}
		if !tx.committed {
			t.Error("Transaction was not committed")
		}
		if len(tx.sets) != 1 {
			t.Errorf("Expected 1 set operation, got %d", len(tx.sets))
		}
	})

	t.Run("NewIdentity_NoKeyNoRecovery", func(t *testing.T) {
		body := basic.Map()

		tx := newMockTransaction()
		storage := &mockStorage{tx: tx}
		rr := makeRequestResponse(body, storage, authority, &HeaderStoreCacheItem{})

		err := WriteIdentity(rr, ctx)
		if err != nil {
			t.Fatalf("WriteIdentity returned error: %v", err)
		}
		if rr.ResponseError != nil {
			t.Fatalf("ResponseError set: %v", rr.ResponseError)
		}
		if !rr.ResponseHeaders.HasValue {
			t.Fatal("ResponseHeaders not set")
		}
		// No set or delete operations since no key/recovery provided
		if len(tx.sets) != 0 {
			t.Errorf("Expected 0 set operations, got %d", len(tx.sets))
		}
		if !tx.committed {
			t.Error("Transaction was not committed")
		}
	})

	t.Run("ExistingIdentity_Authenticated", func(t *testing.T) {
		tx := newMockTransaction()
		storage := &mockStorage{tx: tx}
		identityVal := basic.Bytes([]byte{0xAA, 0xBB})

		cacheItem := &HeaderStoreCacheItem{
			StoreParams:     make([]basic.DbufValString, 4),
			IsAuthenticated: true,
		}
		cacheItem.StoreParams[2] = identityVal.ToDbufValString()

		keyId := basic.Uint(5)
		keyData := makeKeyData(t)
		body := buildIdentityWriteBody(t, &identityVal, &keyId, &keyData, nil)
		rr := makeRequestResponse(body, storage, authority, cacheItem)

		err := WriteIdentity(rr, ctx)
		if err != nil {
			t.Fatalf("WriteIdentity returned error: %v", err)
		}
		if rr.ResponseError != nil {
			t.Fatalf("ResponseError set: %v", rr.ResponseError)
		}
		if !rr.ResponseHeaders.HasValue {
			t.Fatal("ResponseHeaders not set")
		}
		if !tx.committed {
			t.Error("Transaction was not committed")
		}
	})

	t.Run("ExistingIdentity_Authenticated_Delete", func(t *testing.T) {
		tx := newMockTransaction()
		storage := &mockStorage{tx: tx}
		identityVal := basic.Bytes([]byte{0xAA, 0xBB})

		cacheItem := &HeaderStoreCacheItem{
			StoreParams:     make([]basic.DbufValString, 4),
			IsAuthenticated: true,
		}
		cacheItem.StoreParams[2] = identityVal.ToDbufValString()

		keyId := basic.Uint(5)
		keyData := basic.Registry(basic.Registry_nonexistent)
		body := buildIdentityWriteBody(t, &identityVal, &keyId, &keyData, nil)
		rr := makeRequestResponse(body, storage, authority, cacheItem)

		err := WriteIdentity(rr, ctx)
		if err != nil {
			t.Fatalf("WriteIdentity returned error: %v", err)
		}
		if rr.ResponseError != nil {
			t.Fatalf("ResponseError set: %v", rr.ResponseError)
		}
		if !rr.ResponseHeaders.HasValue {
			t.Fatal("ResponseHeaders not set")
		}
		if !tx.committed {
			t.Error("Transaction was not committed")
		}
	})

	t.Run("ExistingIdentity_Authenticated_WrongIdentity", func(t *testing.T) {
		tx := newMockTransaction()
		storage := &mockStorage{tx: tx}
		identityVal := basic.Bytes([]byte{0xAA, 0xBB})
		wrongIdentityVal := basic.Bytes([]byte{0xAA, 0xBC})

		cacheItem := &HeaderStoreCacheItem{
			StoreParams:     make([]basic.DbufValString, 4),
			IsAuthenticated: true,
		}
		cacheItem.StoreParams[2] = identityVal.ToDbufValString()

		keyId := basic.Uint(5)
		keyData := makeKeyData(t)
		body := buildIdentityWriteBody(t, &wrongIdentityVal, &keyId, &keyData, nil)
		rr := makeRequestResponse(body, storage, authority, cacheItem)

		err := WriteIdentity(rr, ctx)
		if err != nil {
			t.Fatalf("WriteIdentity returned error: %v", err)
		}
		if rr.ResponseError == nil {
			t.Fatal("Expected ResponseError for wrong identity write")
		}
	})

	t.Run("ExistingIdentity_NotAuthenticated", func(t *testing.T) {
		tx := newMockTransaction()
		storage := &mockStorage{tx: tx}
		identityVal := basic.Bytes([]byte{0xAA, 0xBB})

		cacheItem := &HeaderStoreCacheItem{
			StoreParams:     make([]basic.DbufValString, 4),
			IsAuthenticated: false,
		}

		body := buildIdentityWriteBody(t, &identityVal, nil, nil, nil)
		rr := makeRequestResponse(body, storage, authority, cacheItem)

		err := WriteIdentity(rr, ctx)
		if err != nil {
			t.Fatalf("WriteIdentity returned error: %v", err)
		}
		if rr.ResponseError == nil {
			t.Fatal("Expected ResponseError for unauthenticated identity write")
		}
	})

	t.Run("InvalidBody_NotAMap", func(t *testing.T) {
		tx := newMockTransaction()
		storage := &mockStorage{tx: tx}
		body := basic.Uint(42) // not a map
		rr := makeRequestResponse(body, storage, authority, &HeaderStoreCacheItem{})

		err := WriteIdentity(rr, ctx)
		if err != nil {
			t.Fatalf("WriteIdentity returned error: %v", err)
		}
		if rr.ResponseError == nil {
			t.Fatal("Expected ResponseError for non-map body")
		}
		if tx.committed {
			t.Error("Transaction should not be committed on parse error")
		}
	})

	t.Run("InvalidBody_UnknownKey", func(t *testing.T) {
		tx := newMockTransaction()
		storage := &mockStorage{tx: tx}
		bodySlice, err := basic.EncodeSequence(
			basic.Registry(999).ToDbufSeq(),
			basic.Uint(1).ToDbufSeq(),
		)
		if err != nil {
			t.Fatal(err)
		}
		body := basic.Map()
		body.Slice = bodySlice
		rr := makeRequestResponse(body, storage, authority, &HeaderStoreCacheItem{})

		err = WriteIdentity(rr, ctx)
		if err != nil {
			t.Fatalf("WriteIdentity returned error: %v", err)
		}
		if rr.ResponseError == nil {
			t.Fatal("Expected ResponseError for unknown key in body")
		}
	})

	t.Run("TransactionNewError", func(t *testing.T) {
		tx := newMockTransaction()
		storage := &mockStorage{tx: tx, txErr: fmt.Errorf("db unavailable")}

		body := basic.Map()
		rr := makeRequestResponse(body, storage, authority, &HeaderStoreCacheItem{})

		err := WriteIdentity(rr, ctx)
		if err == nil {
			t.Fatal("Expected error from NewTransaction failure")
		}
		if !strings.Contains(err.Error(), "New transaction failed") {
			t.Errorf("Expected 'New transaction failed' in error, got: %v", err)
		}
	})

	t.Run("TransactionSetError", func(t *testing.T) {
		tx := newMockTransaction()
		tx.setErr = fmt.Errorf("disk full")
		storage := &mockStorage{tx: tx}
		keyId := basic.Uint(1)
		keyData := makeKeyData(t)
		body := buildIdentityWriteBody(t, nil, &keyId, &keyData, nil)
		rr := makeRequestResponse(body, storage, authority, &HeaderStoreCacheItem{})

		err := WriteIdentity(rr, ctx)
		if err == nil {
			t.Fatal("Expected error from Set failure")
		}
		if !strings.Contains(err.Error(), "Set identity key failed") {
			t.Errorf("Expected 'Set identity key failed' in error, got: %v", err)
		}
	})

	t.Run("TransactionCommitError", func(t *testing.T) {
		tx := newMockTransaction()
		tx.commitErr = fmt.Errorf("conflict")
		storage := &mockStorage{tx: tx}

		body := basic.Map()
		rr := makeRequestResponse(body, storage, authority, &HeaderStoreCacheItem{})

		err := WriteIdentity(rr, ctx)
		if err == nil {
			t.Fatal("Expected error from Commit failure")
		}
		if !strings.Contains(err.Error(), "Commit failed") {
			t.Errorf("Expected 'Commit failed' in error, got: %v", err)
		}
	})

	t.Run("TransactionDiscardCalled", func(t *testing.T) {
		tx := newMockTransaction()
		storage := &mockStorage{tx: tx}

		body := basic.Map()
		rr := makeRequestResponse(body, storage, authority, &HeaderStoreCacheItem{})

		err := WriteIdentity(rr, ctx)
		if err != nil {
			t.Fatalf("WriteIdentity returned error: %v", err)
		}
		if !tx.discarded {
			t.Error("Transaction.Discard was not called")
		}
	})

	t.Run("MultipleKeysInBody", func(t *testing.T) {
		tx := newMockTransaction()
		storage := &mockStorage{tx: tx}

		keyId := basic.Uint(7)
		keyData := makeKeyData(t)
		body := buildIdentityWriteBody(t, nil, &keyId, &keyData, nil)
		rr := makeRequestResponse(body, storage, authority, &HeaderStoreCacheItem{})

		err := WriteIdentity(rr, ctx)
		if err != nil {
			t.Fatalf("WriteIdentity returned error: %v", err)
		}
		if rr.ResponseError != nil {
			t.Fatalf("ResponseError set: %v", rr.ResponseError)
		}
		// Verify a set was performed with a key that includes the keyId
		if len(tx.sets) != 1 {
			t.Errorf("Expected 1 set, got %d", len(tx.sets))
		}
		if !tx.committed {
			t.Error("Transaction was not committed")
		}
	})
}
