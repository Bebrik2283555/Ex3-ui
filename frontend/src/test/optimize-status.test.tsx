import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { expect, it, vi } from 'vitest';

import type { OptimizeStatus } from '@/api/queries/useSystemTools';
import OptimizePage from '@/pages/optimize/OptimizePage';
import { HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';

vi.mock('@/layouts/AppSidebar', () => ({ default: () => null }));

function renderOptimizePage() {
  renderWithProviders(
    <MemoryRouter>
      <OptimizePage />
    </MemoryRouter>,
  );
}

const initialStatus: OptimizeStatus = {
  platformSupported: true,
  dnsSet: false,
  dnsResolvers: ['127.0.0.53'],
  bbrEnabled: false,
  tcpBufferTuned: false,
  swapEnabled: false,
  swapActive: false,
  swapSizeMiB: 0,
};

const appliedStatus: OptimizeStatus = {
  ...initialStatus,
  dnsSet: true,
  dnsResolvers: ['1.1.1.1', '1.0.0.1'],
  bbrEnabled: true,
  tcpBufferTuned: true,
};

async function expectAppliedResult() {
  const titles = await screen.findAllByText('Everything is applied');
  expect(titles).toHaveLength(2);
  const result = titles[1].closest<HTMLElement>('.ant-result-success');
  expect(result).toBeTruthy();
  const revert = screen.getByRole('button', { name: 'Revert' });
  expect(within(result!).getAllByRole('button')).toEqual([revert]);
  expect(screen.queryByRole('button', { name: 'Apply' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Find DNS servers' })).toBeNull();
  expect(screen.queryByRole('checkbox')).toBeNull();
  return revert;
}

it('refreshes live status and replaces the form with the successful Apply result', async () => {
  vi.spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', initialStatus))
    .mockResolvedValueOnce(new Msg(true, '', appliedStatus));
  vi.spyOn(HttpUtil, 'post').mockResolvedValueOnce(new Msg(true, '', ['dns', 'bbr', 'tcp']));

  renderOptimizePage();
  expect(await screen.findByText('DNS resolvers (127.0.0.53)')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Apply' }));

  expect(await screen.findByText('DNS resolvers (1.1.1.1, 1.0.0.1)')).toBeTruthy();
  await expectAppliedResult();
  expect(await screen.findByText('Selected optimizations applied.')).toBeTruthy();
});

it('opens with the successful result and restores the form after Revert', async () => {
  vi.spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', appliedStatus))
    .mockResolvedValueOnce(new Msg(true, '', initialStatus));
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValueOnce(new Msg(true));

  renderOptimizePage();

  fireEvent.click(await expectAppliedResult());
  expect(await screen.findByRole('button', { name: 'Apply' })).toBeTruthy();
  expect(post).toHaveBeenCalledWith('/panel/api/optimize/revert', undefined, { silent: true });
  expect(screen.getByText('DNS resolvers (127.0.0.53)')).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Find DNS servers' })).toBeTruthy();
  expect(screen.getByRole('checkbox', { name: 'Set DNS (immutable)' })).toBeTruthy();
  expect(screen.queryByText('Everything is applied')).toBeNull();
});

it('refreshes the steps already applied when a later step fails', async () => {
  const partialStatus: OptimizeStatus = {
    ...initialStatus,
    dnsSet: true,
    dnsResolvers: ['1.1.1.1', '1.0.0.1'],
    bbrEnabled: true,
  };
  vi.spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', initialStatus))
    .mockResolvedValueOnce(new Msg(true, '', partialStatus));
  vi.spyOn(HttpUtil, 'post').mockResolvedValueOnce(new Msg(false, 'TCP tuning failed'));

  renderOptimizePage();
  fireEvent.click(await screen.findByRole('button', { name: 'Apply' }));

  expect(await screen.findByText('DNS resolvers (1.1.1.1, 1.0.0.1)')).toBeTruthy();
  expect(await screen.findByText('TCP tuning failed')).toBeTruthy();
  expect(screen.queryByText('Selected optimizations applied.')).toBeNull();
  expect(screen.queryByText('Everything is applied')).toBeNull();
  await waitFor(() =>
    expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Apply' }).disabled).toBe(false),
  );
});

it('shows the individual active steps when opened after a partial optimization', async () => {
  const partialStatus: OptimizeStatus = { ...initialStatus, bbrEnabled: true };
  vi.spyOn(HttpUtil, 'get').mockResolvedValueOnce(new Msg(true, '', partialStatus));

  renderOptimizePage();

  const bbr = await screen.findByRole('group', { name: 'BBR enabled' });
  const tcp = screen.getByRole('group', { name: 'TCP buffers tuned' });
  expect(within(bbr).getByRole('img', { name: 'Enabled' })).toBeTruthy();
  expect(within(tcp).getByRole('img', { name: 'Disabled' })).toBeTruthy();
  expect(screen.queryByText('Everything is applied')).toBeNull();
  expect(screen.getByRole('button', { name: 'Apply' })).toBeTruthy();
  expect(screen.getByRole('button', { name: 'Find DNS servers' })).toBeTruthy();
  expect(screen.getByRole('checkbox', { name: 'Set DNS (immutable)' })).toBeTruthy();
});
