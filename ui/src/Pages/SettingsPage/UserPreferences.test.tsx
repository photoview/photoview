import { MockedProvider } from '@apollo/client/testing'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import React from 'react'
import { OrderDirection } from '../../__generated__/globalTypes'
import UserPreferences, {
  CHANGE_USER_PREFERENCES,
  MY_USER_PREFERENCES,
} from './UserPreferences'

const preferences = {
  __typename: 'UserPreferences',
  id: '1',
  language: null,
  defaultAlbumOrderBy: 'title',
  defaultAlbumOrderDirection: OrderDirection.DESC,
}

test('show and change the default album sorting', async () => {
  const changedResult = vi.fn(() => ({
    data: {
      changeUserPreferences: {
        ...preferences,
        defaultAlbumOrderBy: 'updated_at',
      },
    },
  }))

  render(
    <MockedProvider
      mocks={[
        {
          request: { query: MY_USER_PREFERENCES },
          result: { data: { myUserPreferences: preferences } },
        },
        {
          request: {
            query: CHANGE_USER_PREFERENCES,
            // only the changed preference is sent
            variables: { defaultAlbumOrderBy: 'updated_at' },
          },
          result: changedResult,
        },
      ]}
    >
      <UserPreferences />
    </MockedProvider>
  )

  const orderBy = screen.getByLabelText(/Default album sorting/)
  const orderDirection = screen.getByLabelText('Sort direction')

  expect(orderBy).toHaveValue('date_shot')
  expect(orderDirection).toHaveValue('ASC')

  await waitFor(() => expect(orderBy).toHaveValue('title'))
  expect(orderDirection).toHaveValue('DESC')

  fireEvent.change(orderBy, { target: { value: 'updated_at' } })

  await waitFor(() => expect(orderBy).toHaveValue('updated_at'))
  expect(changedResult).toHaveBeenCalledTimes(1)
  expect(orderDirection).toHaveValue('DESC')
})
