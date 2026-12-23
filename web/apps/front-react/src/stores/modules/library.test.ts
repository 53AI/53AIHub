import { beforeEach, describe, expect, it } from 'vitest'
import { useLibraryStore } from './library'

describe('library store', () => {
  beforeEach(() => {
    useLibraryStore.setState({
      library_id: 'iAGDfa',
      files: [],
      dirLoaded: { '/': true },
    })
  })

  it('clears loaded directory markers when leaving a library', () => {
    useLibraryStore.getState().clearState()

    expect(useLibraryStore.getState().dirLoaded).toEqual({})
  })
})
