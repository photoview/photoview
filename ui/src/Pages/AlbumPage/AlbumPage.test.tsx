import { MockedProvider } from '@apollo/client/testing'
import { render, screen } from '@testing-library/react'
import React from 'react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import AlbumPage, {
  ALBUM_DEFAULT_SORTING_QUERY,
  ALBUM_QUERY,
} from './AlbumPage'
import { OrderDirection } from '../../__generated__/globalTypes'

vi.mock('../../hooks/useScrollPagination')

test('AlbumPage renders', () => {
  render(
    <MockedProvider mocks={[]}>
      <MemoryRouter initialEntries={['/album/1']}>
        <Routes>
          <Route path="/album/:id" element={<AlbumPage />} />
        </Routes>
      </MemoryRouter>
    </MockedProvider>
  )

  expect(screen.getByText('Sort')).toBeInTheDocument()
  expect(screen.getByLabelText('Sort direction')).toBeInTheDocument()

  screen.debug()
})

describe('default sorting', () => {
  const albumMock = (
    mediaOrderBy: string,
    orderDirection: OrderDirection,
    title: string
  ) => ({
    request: {
      query: ALBUM_QUERY,
      variables: {
        id: '1',
        onlyFavorites: false,
        mediaOrderBy,
        orderDirection,
        offset: 0,
        limit: 200,
      },
    },
    result: {
      data: { album: { id: '1', title, subAlbums: [], media: [] } },
    },
  })

  const renderAlbumPage = (
    defaultAlbumOrderBy: string | null,
    defaultAlbumOrderDirection: OrderDirection | null
  ) =>
    render(
      <MockedProvider
        mocks={[
          {
            request: { query: ALBUM_DEFAULT_SORTING_QUERY },
            result: {
              data: {
                myUserPreferences: {
                  id: '1',
                  defaultAlbumOrderBy,
                  defaultAlbumOrderDirection,
                },
              },
            },
          },
          albumMock('date_shot', OrderDirection.ASC, 'built-in sorting'),
          albumMock('title', OrderDirection.DESC, 'preferred sorting'),
          albumMock('type', OrderDirection.DESC, 'sorting from url'),
        ]}
        addTypename={false}
        defaultOptions={{
          // disable cache, required to make fragments work
          watchQuery: { fetchPolicy: 'no-cache' },
          query: { fetchPolicy: 'no-cache' },
        }}
      >
        <MemoryRouter initialEntries={['/album/1']}>
          <Routes>
            <Route path="/album/:id" element={<AlbumPage />} />
          </Routes>
        </MemoryRouter>
      </MockedProvider>
    )

  afterEach(() => {
    history.replaceState({}, '', '/')
  })

  test('uses the built-in sorting without a preference', async () => {
    renderAlbumPage(null, null)

    expect(await screen.findByText('built-in sorting')).toBeInTheDocument()
  })

  test('uses the preference of the user', async () => {
    renderAlbumPage('title', OrderDirection.DESC)

    expect(await screen.findByText('preferred sorting')).toBeInTheDocument()
    expect(screen.getByRole('combobox')).toHaveValue('title')
  })

  test('sorting in the url takes precedence over the preference', async () => {
    history.replaceState({}, '', '/?orderBy=type')
    renderAlbumPage('title', OrderDirection.DESC)

    expect(await screen.findByText('sorting from url')).toBeInTheDocument()
  })
})
