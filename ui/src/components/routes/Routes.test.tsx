import React from 'react'

import { ApolloProvider } from '@apollo/client'

import client from '../../apolloClient'
import {
  authToken,
  clearTokenCookie,
  saveTokenCookie,
} from '../../helpers/authentication'
import Routes, { LogoutPage } from './Routes'
import {
  act,
  render,
  screen,
  waitForElementToBeRemoved,
} from '@testing-library/react'
import {
  MemoryRouter,
  Route,
  Routes as RouterRoutes,
} from 'react-router-dom'

vi.mock('../../Pages/LoginPage/LoginPage.tsx', () => () => (
  <div>mocked login page</div>
))

describe('routes', () => {
  // vitest does not support this yet
  // https://github.com/vitest-dev/vitest/issues/960
  test.skip('unauthorized root path should navigate to login page', async () => {
    render(
      <MemoryRouter initialEntries={['/']}>
        <Routes />
      </MemoryRouter>
    )

    await waitForElementToBeRemoved(() =>
      screen.getByText('Loading', { exact: false })
    )

    expect(screen.getByText('mocked login page')).toBeInTheDocument()
  })

  test('invalid page should print a "not found" message', () => {
    render(
      <MemoryRouter initialEntries={['/random_non_existent_page']}>
        <Routes />
      </MemoryRouter>
    )

    expect(screen.getByText('Page not found')).toBeInTheDocument()
  })
})

describe('logout page', () => {
  const originalFetch = globalThis.fetch

  afterEach(() => {
    globalThis.fetch = originalFetch
    vi.useRealTimers()
    clearTokenCookie()
  })

  const renderLogout = () =>
    render(
      <ApolloProvider client={client}>
        <MemoryRouter initialEntries={['/logout']}>
          <RouterRoutes>
            <Route path="/" element={<div>front page</div>} />
            <Route path="/logout" element={<LogoutPage />} />
          </RouterRoutes>
        </MemoryRouter>
      </ApolloProvider>
    )

  test.each([
    ['the session ends', '{"data":{"logout":true}}', 200],
    ['the token is already invalid', 'invalid authorization token\n', 401],
  ])('clears the token cookie after the request when %s', async (_, body, status) => {
    let tokenDuringRequest: string | undefined
    const fetchMock = vi.fn(() => {
      tokenDuringRequest = authToken()
      return Promise.resolve(new Response(body, { status }))
    })
    globalThis.fetch = fetchMock
    saveTokenCookie('MOCK_TOKEN')

    renderLogout()

    expect(await screen.findByText('front page')).toBeInTheDocument()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(tokenDuringRequest).toBe('MOCK_TOKEN')
    expect(authToken()).toBeUndefined()
  })

  test('clears the token cookie when the server does not answer', async () => {
    vi.useFakeTimers()
    globalThis.fetch = vi.fn(() => new Promise<Response>(() => undefined))
    saveTokenCookie('MOCK_TOKEN')

    renderLogout()
    expect(authToken()).toBe('MOCK_TOKEN')

    await act(async () => {
      vi.advanceTimersByTime(5000)
      await Promise.resolve()
    })

    expect(screen.getByText('front page')).toBeInTheDocument()
    expect(authToken()).toBeUndefined()
  })

  test('keeps the token cookie of a newer session', async () => {
    vi.useFakeTimers()
    globalThis.fetch = vi.fn(() => new Promise<Response>(() => undefined))
    saveTokenCookie('MOCK_TOKEN')

    renderLogout()
    saveTokenCookie('NEW_TOKEN')

    await act(async () => {
      vi.advanceTimersByTime(5000)
      await Promise.resolve()
    })

    expect(screen.getByText('front page')).toBeInTheDocument()
    expect(authToken()).toBe('NEW_TOKEN')
  })

  test('sends no request without a token', async () => {
    const fetchMock = vi.fn()
    globalThis.fetch = fetchMock

    renderLogout()

    expect(await screen.findByText('front page')).toBeInTheDocument()
    expect(fetchMock).not.toHaveBeenCalled()
  })
})
