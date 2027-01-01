package service

// A file's bytes are content-addressed, and a blob stays while a row cites it: an asset's (assets.sha256) or a
// Document's source the pass moved to the file store. A row's going frees its hash — the store answers it from
// the door, in the request that took the row — and the service takes the bytes once no database of the
// installation cites the hash: the home's and every base's own are asked, one statement each. The file store and
// the database cannot move together, so the bytes go after the row; a failure to take them is one line by the
// hash, and the worker's sweep comes back for what stands.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/store"
)

// fileGrace is how old a blob must be before the service takes it. A write stands between its Put and its row
// with nothing citing its hash, and a Put of a hash the store holds moves the blob's time: a blob put a moment
// ago may be a write's. A door leaves a young blob, and the worker's sweep takes it an hour later at the least.
const fileGrace = time.Hour

// hashBatch is how many hashes one question of a database names.
const hashBatch = 500

// releaseFiles takes from the file store the bytes a door freed — after the row, since the two stores cannot
// move together: a hash no database cites and whose blob is older than the grace. A young blob stands (a write
// may be between its Put and its row), a cited one stands, and a failure to ask or to take is one log line by
// the hash. what names the door in the log.
func (s *Service) releaseFiles(ctx context.Context, freed []string, what string) {
	if len(freed) == 0 {
		return
	}
	fs, err := s.assetStore()
	if errors.Is(err, errAssetStore) {
		return // no store is set: no bytes were ever put
	}
	if err != nil {
		s.fileFailure("open", "", err, what)
		return
	}
	taken, err := s.takeUncited(ctx, fs, freed, s.now().Add(-fileGrace), what)
	if err != nil {
		s.fileFailure("ask", "", err, what)
		return
	}
	if taken > 0 {
		s.logger.Info("capsa: a file's bytes left the store", "door", what, "count", taken)
	}
}

// SweepFiles is the worker's pass over the file store: every blob the store holds is taken that no database
// cites and that is older than the grace. It answers how many went. A door takes at once what it freed and the
// store is old enough for; what a door left — a young blob, a store that refused — stands here, and so does what
// no door named: a write that failed after its Put, a base deleted before the doors asked. The store's own
// failure to be listed or asked ends the sweep with it, after what went before.
func (s *Service) SweepFiles(ctx context.Context) (taken int, err error) {
	fs, err := s.assetStore()
	if errors.Is(err, errAssetStore) {
		return 0, nil // no store is set
	}
	if err != nil {
		return 0, err
	}
	olderThan := s.now().Add(-fileGrace)
	seen := 0
	defer func() {
		s.logger.Info("capsa: the file store swept", "blobs", seen, "taken", taken)
	}()
	var batch []string
	err = fs.List(ctx, func(b filestore.Blob) error {
		seen++
		if b.ModTime.After(olderThan) {
			return nil // young: a write may stand between its Put and its row
		}
		batch = append(batch, b.SHA256)
		if len(batch) < hashBatch {
			return nil
		}
		n, err := s.takeUncited(ctx, fs, batch, olderThan, "the sweep")
		taken += n
		batch = batch[:0]
		return err
	})
	if err != nil {
		return taken, fmt.Errorf("list the file store: %w", err)
	}
	n, err := s.takeUncited(ctx, fs, batch, olderThan, "the sweep")
	return taken + n, err
}

// takeUncited takes from fs the blobs of the hashes that no database cites and that are older than olderThan,
// a batch a question. The time of each is the store's own, asked of a hash nobody cites alone. A blob the store
// holds not is gone already. The answer is how many went, and the error that ended the question — a database
// that could not be asked: nothing is taken after it, since a row there may cite any of the hashes. what names
// the door, or the sweep, in the log.
func (s *Service) takeUncited(ctx context.Context, fs filestore.Store, hashes []string, olderThan time.Time, what string) (taken int, err error) {
	for start := 0; start < len(hashes); start += hashBatch {
		if err := ctx.Err(); err != nil {
			return taken, fmt.Errorf("the question of the databases was cut: %w", err)
		}
		batch := hashes[start:min(start+hashBatch, len(hashes))]
		cited, err := s.citedEverywhere(ctx, batch)
		if err != nil {
			return taken, err
		}
		for _, sum := range batch {
			if cited[sum] {
				continue
			}
			at, err := fs.ModTime(ctx, sum)
			if errors.Is(err, store.ErrNotFound) {
				continue // gone already
			}
			if err != nil {
				s.fileFailure("ask", sum, err, what)
				continue
			}
			if at.After(olderThan) {
				continue // young: a write may stand between its Put and its row
			}
			err = fs.Delete(ctx, sum)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				s.fileFailure("take", sum, err, what)
				continue
			}
			taken++
		}
	}
	return taken, nil
}

// citedEverywhere asks every database of the installation which of the hashes a row cites. The home is asked
// first and the registry read after it: a base the move carried out of the home between the two is asked where
// it stands now, and never nowhere. A database that cannot be opened ends the question with its error — a row
// there may cite any of the hashes — and the caller takes nothing.
func (s *Service) citedEverywhere(ctx context.Context, hashes []string) (map[string]bool, error) {
	cited := map[string]bool{}
	keep := func(repo store.Store) error {
		sums, err := repo.CitedHashes(ctx, hashes)
		if err != nil {
			return fmt.Errorf("the hashes a database cites: %w", err)
		}
		for _, sum := range sums {
			cited[sum] = true
		}
		return nil
	}
	if err := keep(s.repo); err != nil {
		return nil, err
	}
	if s.baseStores == nil {
		return cited, nil
	}
	rows, err := s.registryDatabases(ctx, nil)
	if err != nil {
		return nil, err
	}
	asked := map[string]bool{}
	for i := range rows {
		b := &rows[i].Bundle
		if b.Database == "" || asked[b.Database] {
			continue // the home's: asked; or a database asked already
		}
		asked[b.Database] = true
		repo, done, err := s.holdStore(ctx, b)
		if err != nil {
			return nil, err
		}
		err = keep(repo)
		done()
		if err != nil {
			return nil, err
		}
	}
	return cited, nil
}

// fileFailure is one line of a file's bytes that stand because a step failed — the store's opening, the question
// of the databases, a blob's time, the take: the step, the door (or the sweep), the hash alone where one is in
// question — a hash is a name, never a byte — and the store's own error.
func (s *Service) fileFailure(step, sum string, err error, what string) {
	if sum == "" {
		s.logger.Warn("capsa: the bytes a door freed stand in the store: the sweep comes back", "step", step, "door", what, "error", err)
		return
	}
	s.logger.Warn("capsa: a file's bytes stand in the store: the sweep comes back", "step", step, "door", what, "sha256", sum, "error", err)
}
