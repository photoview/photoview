/* tslint:disable */
/* eslint-disable */
// @generated
// This file was automatically generated and should not be edited.

import { ScannerJobStatus } from './../../../__generated__/globalTypes'

// ====================================================
// GraphQL query operation: scannerQueueStatusQuery
// ====================================================

export interface scannerQueueStatusQuery_scannerQueueStatus_jobs_album_path {
  __typename: 'Album'
  id: string
  title: string
}

export interface scannerQueueStatusQuery_scannerQueueStatus_jobs_album {
  __typename: 'Album'
  id: string
  title: string
  /**
   * A breadcrumb list of all parent albums down to this one
   */
  path: scannerQueueStatusQuery_scannerQueueStatus_jobs_album_path[]
}

export interface scannerQueueStatusQuery_scannerQueueStatus_jobs {
  __typename: 'ScannerQueueItem'
  status: ScannerJobStatus
  album: scannerQueueStatusQuery_scannerQueueStatus_jobs_album
}

export interface scannerQueueStatusQuery_scannerQueueStatus {
  __typename: 'ScannerQueueStatus'
  /**
   * The running jobs, then the queued ones in the order they will run, the
   * queued ones cut off after queuedLimit.
   */
  jobs: scannerQueueStatusQuery_scannerQueueStatus_jobs[]
  /**
   * Jobs running right now.
   */
  runningCount: number
  /**
   * Jobs waiting to run, including those beyond queuedLimit.
   */
  queuedCount: number
  /**
   * Jobs of the current scan that have finished. Cancelled jobs are not counted.
   */
  finishedCount: number
}

export interface scannerQueueStatusQuery {
  /**
   * Snapshot of what the scanner is currently running or has queued.
   * Admins see every job; other users only see jobs for albums they own, and
   * only those jobs are counted.
   */
  scannerQueueStatus: scannerQueueStatusQuery_scannerQueueStatus
}

export interface scannerQueueStatusQueryVariables {
  queuedLimit: number
}
