import React from 'react'
import { MockedProvider, MockedResponse } from '@apollo/client/testing'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

import {
  SCANNER_QUEUE_STATUS_QUERY,
  CANCEL_ALL_SCAN_JOBS_MUTATION,
  CANCEL_SCAN_JOB_MUTATION,
  ScannerQueueStatus,
} from './ScannerQueueStatus'
import { ScannerJobStatus } from '../../__generated__/globalTypes'

const job = (
  id: string,
  title: string,
  status: ScannerJobStatus,
  path: { id: string; title: string }[] = []
) => ({
  __typename: 'ScannerQueueItem',
  status,
  album: { __typename: 'Album', id, title, path },
})

const queueStatus = (
  jobs: ReturnType<typeof job>[],
  counts: { running: number; queued: number; finished: number }
) => ({
  scannerQueueStatus: {
    __typename: 'ScannerQueueStatus',
    jobs,
    runningCount: counts.running,
    queuedCount: counts.queued,
    finishedCount: counts.finished,
  },
})

const statusRequest = {
  query: SCANNER_QUEUE_STATUS_QUERY,
  variables: { queuedLimit: 20 },
}

const renderWithMocks = (mocks: MockedResponse[]) =>
  render(
    <MockedProvider
      mocks={mocks}
      addTypename={false}
      defaultOptions={{
        watchQuery: { fetchPolicy: 'no-cache' },
        query: { fetchPolicy: 'no-cache' },
      }}
    >
      <ScannerQueueStatus />
    </MockedProvider>
  )

test('shows the progress of the scan and what is left beyond the list', async () => {
  renderWithMocks([
    {
      request: statusRequest,
      result: {
        data: queueStatus(
          [
            job('1', 'Vacation', ScannerJobStatus.RUNNING),
            job('2', 'Birthday', ScannerJobStatus.QUEUED),
          ],
          { running: 1, queued: 3, finished: 4 }
        ),
      },
    },
  ])

  expect(await screen.findByText('Vacation')).toBeInTheDocument()
  expect(screen.getByText('Birthday')).toBeInTheDocument()
  expect(screen.getByText('4 of 8 albums processed (50 %)')).toBeInTheDocument()
  expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '4')
  expect(screen.getByText('and 2 more albums queued')).toBeInTheDocument()
})

test('shows nothing while the scanner is idle', async () => {
  const { container } = renderWithMocks([
    {
      request: statusRequest,
      result: {
        data: queueStatus([], { running: 0, queued: 0, finished: 12 }),
      },
    },
  ])

  await waitFor(() => expect(container).toBeEmptyDOMElement())
})

test('renders queue items and cancels all jobs', async () => {
  let cancelAllCalled = false

  renderWithMocks([
    {
      request: statusRequest,
      result: {
        data: queueStatus([job('1', 'Vacation', ScannerJobStatus.RUNNING)], {
          running: 1,
          queued: 0,
          finished: 0,
        }),
      },
    },
    {
      request: { query: CANCEL_ALL_SCAN_JOBS_MUTATION },
      result: () => {
        cancelAllCalled = true
        return { data: { cancelAllScanJobs: 1 } }
      },
    },
    {
      request: statusRequest,
      result: { data: queueStatus([], { running: 0, queued: 0, finished: 0 }) },
    },
  ])

  expect(await screen.findByText('Vacation')).toBeInTheDocument()
  expect(screen.queryByText(/more album/)).not.toBeInTheDocument()

  await userEvent.click(screen.getByText('Cancel all'))

  await waitFor(() => expect(cancelAllCalled).toBe(true))
})

test('cancelling one job updates the list right away', async () => {
  renderWithMocks([
    {
      request: statusRequest,
      result: {
        data: queueStatus(
          [
            job('1', 'Vacation', ScannerJobStatus.RUNNING),
            job('2', 'Birthday', ScannerJobStatus.QUEUED, [
              { id: '3', title: 'Family' },
            ]),
          ],
          { running: 1, queued: 1, finished: 0 }
        ),
      },
    },
    {
      request: {
        query: CANCEL_SCAN_JOB_MUTATION,
        variables: { albumId: '2' },
      },
      result: { data: { cancelScanJob: true } },
    },
    {
      request: statusRequest,
      result: {
        data: queueStatus([job('1', 'Vacation', ScannerJobStatus.RUNNING)], {
          running: 1,
          queued: 0,
          finished: 0,
        }),
      },
    },
  ])

  // The full breadcrumb stays available where the row cuts it off.
  expect(await screen.findByTitle('Family / Birthday')).toBeInTheDocument()

  await userEvent.click(screen.getAllByRole('button', { name: 'Cancel' })[1])

  // Well within the poll interval, so this is the refetch and not the poll.
  await waitFor(() =>
    expect(screen.queryByText('Family / Birthday')).not.toBeInTheDocument()
  )
  expect(screen.getByText('Vacation')).toBeInTheDocument()
})
