// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
//go:build linux
// +build linux

package linux

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/fsnotify/fsnotify"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWatchFirstAvailable(t *testing.T) {
	cases := []struct {
		name   string
		create []int // indexes of the candidate files that exist
		want   int   // index of the candidate expected to be watched, -1 when none can be
	}{
		{name: "first file exists", create: []int{0}, want: 0},
		{name: "falls back to the second file", create: []int{1}, want: 1},
		{name: "falls back to the third file (SLES 16 ndb)", create: []int{2}, want: 2},
		{name: "prefers the earlier file when several exist", create: []int{1, 2}, want: 1},
		{name: "none exists", create: nil, want: -1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			candidates := []string{
				filepath.Join(dir, "Installtid"),
				filepath.Join(dir, "rpmdb.sqlite"),
				filepath.Join(dir, "Packages.db"),
			}
			for _, i := range tc.create {
				require.NoError(t, os.WriteFile(candidates[i], nil, 0o600))
			}

			watcher, err := fsnotify.NewWatcher()
			require.NoError(t, err)
			t.Cleanup(func() { _ = watcher.Close() })

			got, err := watchFirstAvailable(watcher, candidates)

			if tc.want == -1 {
				require.Error(t, err)
				assert.ErrorIs(t, err, fs.ErrNotExist)
				for _, candidate := range candidates {
					assert.ErrorContains(t, err, candidate)
				}

				return
			}

			require.NoError(t, err)
			assert.Equal(t, candidates[tc.want], got)
		})
	}
}
