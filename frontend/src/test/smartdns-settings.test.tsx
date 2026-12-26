import { fireEvent, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { expect, it, vi } from 'vitest';

import HostsFilePage from '@/pages/hostsfile/HostsFilePage';
import { renderWithProviders } from './test-utils';

const { saveSettings, checkAvailability, testDns, resolve } = vi.hoisted(() => ({
  saveSettings: vi.fn(async () => ({ success: true })),
  checkAvailability: vi.fn(async () => ({
    success: true,
    obj: [
      { server: '1.1.1.1', success: true, latencyMs: 8 },
      { server: '8.8.8.8', success: false, latencyMs: 0 },
    ],
  })),
  testDns: vi.fn(async () => ({
    success: true,
    obj: [{ server: '1.1.1.1', verified: 1, total: 2, selected: 1, latencyMs: 15 }],
  })),
  resolve: vi.fn(),
}));
vi.mock('@/layouts/AppSidebar', () => ({ default: () => null }));
vi.mock('@/api/queries/useSystemTools', () => ({
  useHostsFile: () => ({}),
  useHostsFileMutations: () => ({}),
  useDnsResolverStatus: () => ({
    data: {
      dnsServer: '1.1.1.1',
      dnsServers: ['1.1.1.1', '8.8.8.8'],
      intervalHours: 12,
      enabled: false,
      domains: ['example.com', 'example.org'],
      presets: { udp: ['1.1.1.1', '8.8.8.8'] },
      entries: [],
    },
    refetch: vi.fn(),
  }),
  useDnsResolverMutations: () => ({ saveSettings, checkAvailability, testDns, resolve }),
}));

it('previews a SmartDNS group without writing hosts and saves only on request', async () => {
  renderWithProviders(
    <MemoryRouter>
      <HostsFilePage />
    </MemoryRouter>,
  );
  fireEvent.click(screen.getByRole('tab', { name: 'SmartDNS' }));
  expect(await screen.findByText('1.1.1.1')).toBeTruthy();
  expect(screen.queryByRole('button', { name: /UDP|DoH/ })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Check DNS' }));
  expect(await screen.findByText('Response: 8 ms')).toBeTruthy();
  expect(screen.getByText('Connection error')).toBeTruthy();
  expect(checkAvailability).toHaveBeenCalledWith(['1.1.1.1', '8.8.8.8']);
  expect(testDns).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Check resolution' }));
  expect(await screen.findByText('1/2')).toBeTruthy();
  expect(screen.queryByText('Response: 8 ms')).toBeNull();
  expect(testDns).toHaveBeenCalledWith(['1.1.1.1', '8.8.8.8']);
  expect(saveSettings).not.toHaveBeenCalled();
  expect(resolve).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
  await waitFor(() =>
    expect(saveSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        dnsServers: ['1.1.1.1', '8.8.8.8'],
        enabled: false,
      }),
    ),
  );
});
