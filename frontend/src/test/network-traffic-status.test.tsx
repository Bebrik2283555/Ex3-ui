import { act, renderHook, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { Status } from '@/models/status';
import { StatusSchema } from '@/schemas/status';
import ThroughputCard from '@/pages/index/ThroughputCard';
import { useOverviewHistory } from '@/pages/index/useOverviewHistory';
import { HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';

vi.mock('@/components/viz', () => ({ Sparkline: () => null }));
afterEach(() => vi.restoreAllMocks());

describe('network traffic status', () => {
  it('preserves selected interface metadata and displays unavailable metrics as missing', () => {
    const status = new Status(
      StatusSchema.parse({
        networkInterface: {
          mode: 'manual',
          name: 'removed0',
          available: false,
          error: 'device removed',
        },
        unavailableMetrics: ['netTraffic', 'netUp', 'netDown'],
        netIO: { up: 0, down: 0 },
        netTraffic: { sent: 0, recv: 0 },
      }),
    );
    expect(status.networkInterface).toEqual({
      mode: 'manual',
      name: 'removed0',
      available: false,
      error: 'device removed',
    });
    renderWithProviders(
      <ThroughputCard
        status={status}
        up={[100]}
        down={[200]}
        labels={['12:00']}
        isMobile={false}
      />,
    );
    expect(
      screen.getByText(
        'The selected network interface is unavailable. Choose an available interface or another monitoring mode.',
      ),
    ).toBeTruthy();
    expect(screen.getAllByText('—')).toHaveLength(4);
  });

  it('shows measured totals while the rate is waiting for a second sample', () => {
    const status = new Status({
      unavailableMetrics: ['netUp', 'netDown'],
      netIO: { up: 0, down: 0 },
      netTraffic: { sent: 1_024, recv: 2_048 },
    });
    renderWithProviders(
      <ThroughputCard status={status} up={[]} down={[]} labels={[]} isMobile={false} />,
    );
    expect(screen.getAllByText('—')).toHaveLength(2);
    expect(screen.getByText('1.00 KB')).toBeTruthy();
    expect(screen.getByText('2.00 KB')).toBeTruthy();
  });

  it('does not turn unavailable network samples into real zero throughput history', async () => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', []));
    const { result, rerender } = renderHook(({ status }) => useOverviewHistory(status, true), {
      initialProps: { status: new Status({ netIO: { up: 100, down: 200 } }) },
    });
    await act(async () => {});
    rerender({
      status: new Status({
        unavailableMetrics: ['netUp', 'netDown'],
        netIO: { up: 0, down: 0 },
      }),
    });
    expect(result.current.series.netUp).toEqual([100]);
    expect(result.current.series.netDown).toEqual([200]);
    expect(result.current.networkLabels).toHaveLength(1);
    rerender({ status: new Status({ netIO: { up: 300, down: 400 } }) });
    expect(result.current.series.netUp).toEqual([100, 300]);
  });

  it('keeps throughput aligned to measured timestamps when a history bucket is missing', async () => {
    const timestamps = [60, 120, 180];
    const netUp = [
      { t: timestamps[0], v: 0 },
      { t: timestamps[2], v: 300 },
    ];
    const netDown = [
      { t: timestamps[0], v: 10 },
      { t: timestamps[2], v: 400 },
    ];
    const cpu = timestamps.map((t) => ({ t, v: 20 }));
    vi.spyOn(HttpUtil, 'get').mockImplementation(async (path) =>
      path.includes('/overviewHistory/')
        ? new Msg(true, '', { netUp, netDown, cpu })
        : new Msg(true, '', []),
    );

    const status = new Status();
    const { result } = renderHook(() => useOverviewHistory(status, true, 60));
    await waitFor(() => expect(result.current.series.netUp).toEqual([0, 300]));
    expect(result.current.series.netDown).toEqual([10, 400]);
    expect(result.current.networkLabels).toEqual([
      result.current.labels[0],
      result.current.labels[2],
    ]);
  });
});
