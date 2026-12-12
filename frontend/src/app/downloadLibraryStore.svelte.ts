import type * as downloads from '../../bindings/PSNWDL/internal/downloads'

export const downloadLibraryState = $state({
  titles: [] as downloads.Title[],
  loading: false,
  updating: false,
  error: null as string | null,
  initialized: false,
})
