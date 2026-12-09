import React from 'react'
import { gql, useMutation, useQuery } from '@apollo/client'
import { useTranslation } from 'react-i18next'
import { InputLabelTitle } from './SettingsPage'
import { ScannerJobStatus } from '../../__generated__/globalTypes'
import {
  scannerQueueStatusQuery,
  scannerQueueStatusQueryVariables,
  scannerQueueStatusQuery_scannerQueueStatus_jobs,
} from './__generated__/scannerQueueStatusQuery'
import {
  cancelScanJobMutation,
  cancelScanJobMutationVariables,
} from './__generated__/cancelScanJobMutation'
import { cancelAllScanJobsMutation } from './__generated__/cancelAllScanJobsMutation'
import { ReactComponent as DismissIcon } from '../../components/messages/icons/dismissIcon.svg'
import { Button } from '../../primitives/form/Input'

export const SCANNER_QUEUE_STATUS_QUERY = gql`
  query scannerQueueStatusQuery($queuedLimit: Int!) {
    scannerQueueStatus(queuedLimit: $queuedLimit) {
      jobs {
        status
        album {
          id
          title
          path {
            id
            title
          }
        }
      }
      runningCount
      queuedCount
      finishedCount
    }
  }
`

export const CANCEL_SCAN_JOB_MUTATION = gql`
  mutation cancelScanJobMutation($albumId: ID!) {
    cancelScanJob(albumId: $albumId)
  }
`

export const CANCEL_ALL_SCAN_JOBS_MUTATION = gql`
  mutation cancelAllScanJobsMutation {
    cancelAllScanJobs
  }
`

// A scan can queue thousands of albums. Only the first few are listed, each
// with its breadcrumb; the rest only show up in the counts.
const QUEUED_LIMIT = 20

// The queue changes one album at a time, which on a large library takes
// seconds per album: polling faster only adds load to the scan it watches.
const POLL_INTERVAL = 5000

const albumBreadcrumb = (
  item: scannerQueueStatusQuery_scannerQueueStatus_jobs
): string => {
  const ancestors = item.album.path
    .slice()
    .reverse()
    .map(a => a.title)
  return [...ancestors, item.album.title].join(' / ')
}

type QueueRowProps = {
  item: scannerQueueStatusQuery_scannerQueueStatus_jobs
  statusLabel: string
  statusClassName: string
  onCancelled: () => void
}

const QueueRow = ({
  item,
  statusLabel,
  statusClassName,
  onCancelled,
}: QueueRowProps) => {
  const { t } = useTranslation()
  const [cancelScanJob, { loading }] = useMutation<
    cancelScanJobMutation,
    cancelScanJobMutationVariables
  >(CANCEL_SCAN_JOB_MUTATION, {
    // Called without the mutation's result, which refetch would take as
    // query variables.
    onCompleted: () => onCancelled(),
    // The global Apollo error link already shows a toast; this only
    // consumes the rejected promise so it isn't left unhandled.
    onError: () => undefined,
  })

  const breadcrumb = albumBreadcrumb(item)

  return (
    <li className="flex justify-between items-center gap-4 py-1 border-b border-gray-100 dark:border-dark-border2">
      <span className="truncate" title={breadcrumb}>
        {breadcrumb}
      </span>
      <span className="flex items-center gap-2 shrink-0">
        <span className={statusClassName}>{statusLabel}</span>
        <button
          title={t('settings.scanner.queue_status.cancel', 'Cancel')}
          aria-label={t('settings.scanner.queue_status.cancel', 'Cancel')}
          disabled={loading}
          onClick={() =>
            cancelScanJob({ variables: { albumId: item.album.id } })
          }
          className="p-1 disabled:opacity-40"
        >
          <DismissIcon className="w-[10px] h-[10px] text-gray-500 dark:text-gray-300" />
        </button>
      </span>
    </li>
  )
}

export const ScannerQueueStatus = () => {
  const { t, i18n } = useTranslation()
  const { data, refetch } = useQuery<
    scannerQueueStatusQuery,
    scannerQueueStatusQueryVariables
  >(SCANNER_QUEUE_STATUS_QUERY, {
    variables: { queuedLimit: QUEUED_LIMIT },
    pollInterval: POLL_INTERVAL,
  })
  const [cancelAllScanJobs, { loading: cancellingAll }] =
    useMutation<cancelAllScanJobsMutation>(CANCEL_ALL_SCAN_JOBS_MUTATION, {
      onCompleted: () => refetch(),
      onError: () => undefined,
    })

  const status = data?.scannerQueueStatus
  if (!status || status.runningCount + status.queuedCount === 0) return null

  const running = status.jobs.filter(i => i.status === ScannerJobStatus.RUNNING)
  const queued = status.jobs.filter(i => i.status === ScannerJobStatus.QUEUED)
  const moreQueued = status.queuedCount - queued.length

  const total = status.finishedCount + status.runningCount + status.queuedCount
  const percent = Math.floor((status.finishedCount / total) * 100)
  const formatNumber = (n: number) => n.toLocaleString(i18n.language)

  return (
    <div>
      <div className="flex justify-between items-center">
        <InputLabelTitle>
          {t('settings.scanner.queue_status.title', 'Scan queue')}
        </InputLabelTitle>
        <Button onClick={() => cancelAllScanJobs()} disabled={cancellingAll}>
          {t('settings.scanner.queue_status.cancel_all', 'Cancel all')}
        </Button>
      </div>
      <div className="mt-2 text-sm">
        {t(
          'settings.scanner.queue_status.progress',
          '{{finished}} of {{total}} albums processed ({{percent}} %)',
          {
            finished: formatNumber(status.finishedCount),
            total: formatNumber(total),
            percent,
          }
        )}
      </div>
      <div
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={total}
        aria-valuenow={status.finishedCount}
        className="mt-1 h-2 w-full rounded bg-gray-200 dark:bg-dark-border2 overflow-hidden"
      >
        <div
          className="h-full bg-green-600 transition-[width] duration-500"
          style={{ width: `${percent}%` }}
        />
      </div>
      <ul className="text-sm mt-2 max-h-64 overflow-y-auto">
        {running.map(item => (
          <QueueRow
            key={item.album.id}
            item={item}
            statusLabel={t('settings.scanner.queue_status.running', 'Running')}
            statusClassName="text-green-600"
            onCancelled={refetch}
          />
        ))}
        {queued.map(item => (
          <QueueRow
            key={item.album.id}
            item={item}
            statusLabel={t('settings.scanner.queue_status.queued', 'Queued')}
            statusClassName="text-gray-400"
            onCancelled={refetch}
          />
        ))}
      </ul>
      {moreQueued > 0 && (
        <div className="text-sm text-gray-500 dark:text-gray-400 mt-1">
          {t(
            'settings.scanner.queue_status.more_queued',
            'and {{formatted}} more albums queued',
            {
              count: moreQueued,
              formatted: formatNumber(moreQueued),
              defaultValue_one: 'and {{formatted}} more album queued',
            }
          )}
        </div>
      )}
    </div>
  )
}

export default ScannerQueueStatus
