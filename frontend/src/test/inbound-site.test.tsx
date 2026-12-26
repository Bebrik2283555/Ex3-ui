import { fireEvent, screen, within, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';

import type { InboundSiteStatus } from '@/api/queries/useInboundSiteStatus';
import InboundFormModal from '@/pages/inbounds/form/InboundFormModal';
import { DBInbound } from '@/models/dbinbound';
import { HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';

const emptySite = { domain: '', theme: '', bindings: [] };
const occupiedSite = {
  domain: 'site.example.com',
  theme: 'nature',
  certFile: '/certs/site/fullchain.pem',
  keyFile: '/certs/site/key.pem',
  bindings: [{ id: 7, enabled: true }],
};

async function siteConfirmation() {
  const title = await screen.findByText('Placeholder website');
  const dialog = title.closest<HTMLElement>('[role="dialog"]');
  if (!dialog) throw new Error('Website confirmation dialog not found');
  return within(dialog);
}

function inboundWrites(calls: Parameters<typeof HttpUtil.post>[]) {
  return calls.filter(
    ([url]) => url === '/panel/api/inbounds/add' || url.startsWith('/panel/api/inbounds/update/'),
  );
}

function renderSiteForm(
  siteStatus: InboundSiteStatus,
  options: {
    domain?: string;
    id?: number;
    nodeId?: number;
    security?: 'none' | 'tls';
    legacy?: boolean;
  } = {},
) {
  const { domain = 'site.example.com', id = 42, nodeId, security = 'tls', legacy } = options;
  const inbound = new DBInbound({
    id,
    nodeId: nodeId ?? null,
    port: 10443,
    listen: '127.0.0.1',
    protocol: 'vless',
    settings: { decryption: 'none', encryption: 'none' },
    streamSettings: {
      network: 'xhttp',
      security,
      xhttpSettings: { host: domain, path: '/entry' },
      ...(security === 'tls'
        ? {
            tlsSettings: {
              serverName: legacy ? ' ' : domain,
              certificates: [
                ...(legacy ? [{ usage: 'verify', certificateFile: '/test/ca.pem' }] : []),
                { certificateFile: '/test/cert.pem', keyFile: '/test/key.pem' },
              ],
            },
          }
        : {}),
    },
  });
  const onSaved = vi.fn();
  renderWithProviders(
    <InboundFormModal
      mode="edit"
      open
      dbInbound={inbound}
      dbInbounds={[inbound]}
      siteStatus={siteStatus}
      onClose={() => {}}
      onSaved={onSaved}
    />,
  );
  return onSaved;
}

it('confirms the theme and saves the inbound and new site in a single update', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true));
  const onSaved = renderSiteForm(emptySite);

  fireEvent.click(await screen.findByRole('button', { name: 'Add a placeholder website' }));
  const dialog = await siteConfirmation();
  expect(dialog.getByText('Random')).toBeTruthy();
  expect(dialog.getByText(/Port 443 must be (available|free)/)).toBeTruthy();
  expect(inboundWrites(post.mock.calls)).toEqual([]);
  fireEvent.click(dialog.getByRole('button', { name: 'Create' }));

  await waitFor(() => expect(onSaved).toHaveBeenCalledWith(true));
  expect(inboundWrites(post.mock.calls)).toEqual([
    [
      '/panel/api/inbounds/update/42',
      expect.objectContaining({
        protocol: 'vless',
        siteAction: 'create',
        siteTheme: 'random',
      }),
    ],
  ]);
});

it('creates a site from an older local inbound using its stored host and TLS key pair', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true));
  const onSaved = renderSiteForm(emptySite, { legacy: true, nodeId: 0 });

  fireEvent.click(await screen.findByRole('button', { name: 'Add a placeholder website' }));
  const dialog = await siteConfirmation();
  fireEvent.click(dialog.getByRole('button', { name: 'Create' }));

  await waitFor(() => expect(onSaved).toHaveBeenCalledWith(true));
  expect(inboundWrites(post.mock.calls)).toEqual([
    [
      '/panel/api/inbounds/update/42',
      expect.objectContaining({
        siteAction: 'create',
        streamSettings: expect.stringContaining('/test/key.pem'),
      }),
    ],
  ]);
});

it('offers site creation for a loopback XHTTP listener behind a former TLS proxy', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true));
  const onSaved = renderSiteForm(emptySite, { security: 'none' });
  fireEvent.click(await screen.findByRole('button', { name: 'Add a placeholder website' }));
  const dialog = await siteConfirmation();
  fireEvent.click(dialog.getByRole('button', { name: 'Create' }));
  await waitFor(() => expect(onSaved).toHaveBeenCalledWith(true));
  expect(inboundWrites(post.mock.calls)).toEqual([
    ['/panel/api/inbounds/update/42', expect.objectContaining({ siteAction: 'create' })],
  ]);
});

it('connects another inbound for the same domain without choosing a theme', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true));
  const onSaved = renderSiteForm(occupiedSite);

  fireEvent.click(await screen.findByRole('button', { name: 'Connect' }));
  const dialog = await siteConfirmation();
  expect(dialog.queryByRole('combobox')).toBeNull();
  fireEvent.click(dialog.getByRole('button', { name: 'Connect' }));

  await waitFor(() => expect(onSaved).toHaveBeenCalledWith(true));
  const writes = inboundWrites(post.mock.calls);
  expect(writes).toEqual([
    ['/panel/api/inbounds/update/42', expect.objectContaining({ siteAction: 'attach' })],
  ]);
  expect(writes[0][1]).not.toHaveProperty('siteTheme');
});

it('can remove the last site from a bound inbound whose transport no longer has TLS', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true));
  const onSaved = renderSiteForm(occupiedSite, { id: 7, security: 'none' });

  fireEvent.click(await screen.findByRole('button', { name: 'Remove website' }));
  const dialog = await siteConfirmation();
  fireEvent.click(dialog.getByRole('button', { name: 'Remove website' }));

  await waitFor(() => expect(onSaved).toHaveBeenCalledWith(true));
  expect(inboundWrites(post.mock.calls)).toEqual([
    ['/panel/api/inbounds/update/7', expect.objectContaining({ siteAction: 'detach' })],
  ]);
});

it('explains the domain restriction and hides site actions on other domains', async () => {
  renderSiteForm(occupiedSite, { domain: 'other.example.com' });
  expect(await screen.findByText(/A website already exists on site\.example\.com/)).toBeTruthy();
  expect(screen.queryByRole('button', { name: 'Connect' })).toBeNull();
});

it.each(['create', 'attach'] as const)(
  'keeps the template open after site %s and saves the name without a duplicate',
  async (action) => {
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(
      new Msg(true, '', {
        id: 43,
        protocol: 'vless',
        listen: '127.0.0.1',
        port: 31337,
        tag: 'in-31337-tcp',
        settings: '{"clients":[],"decryption":"none"}',
        streamSettings:
          '{"network":"xhttp","security":"none","xhttpSettings":{"host":"site.example.com","path":"/media/live/"}}',
      }),
    );
    const onClose = vi.fn();
    const onSaved = vi.fn();
    renderWithProviders(
      <InboundFormModal
        mode="add"
        open
        dbInbound={null}
        dbInbounds={[]}
        siteStatus={action === 'attach' ? occupiedSite : emptySite}
        onClose={onClose}
        onSaved={onSaved}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Create from template' }));
    fireEvent.click(await screen.findByText('vless + XHTTP + TLS'));
    fireEvent.change(await screen.findByRole('textbox', { name: 'Set up your domain' }), {
      target: { value: 'site.example.com' },
    });
    if (action === 'attach') {
      fireEvent.click(screen.getByRole('button', { name: 'Use certificate' }));
      expect(post.mock.calls.some(([url]) => url === '/panel/api/server/issueCertificate')).toBe(
        false,
      );
    } else {
      vi.spyOn(HttpUtil, 'get').mockResolvedValueOnce(
        new Msg(true, '', { matched: true, ips: ['192.0.2.1'] }),
      );
      post.mockResolvedValueOnce(new Msg(true, '', occupiedSite));
      fireEvent.click(screen.getByRole('button', { name: 'Check DNS' }));
      fireEvent.click(await screen.findByRole('button', { name: 'Issue certificate' }));
    }
    expect(inboundWrites(post.mock.calls)).toEqual([]);

    fireEvent.click(
      await screen.findByRole('button', {
        name: action === 'attach' ? 'Connect' : 'Add a placeholder website',
      }),
    );
    const dialog = await siteConfirmation();
    fireEvent.click(
      dialog.getByRole('button', { name: action === 'attach' ? 'Connect' : 'Create' }),
    );
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(true));
    expect(inboundWrites(post.mock.calls)).toEqual([
      [
        '/panel/api/inbounds/add',
        expect.objectContaining({
          siteAction: action,
          streamSettings: expect.stringContaining('/certs/site/fullchain.pem'),
        }),
      ],
    ]);
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.change(await screen.findByRole('textbox', { name: 'Remark' }), {
      target: { value: 'New name' },
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Save Changes' }));
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    const writes = inboundWrites(post.mock.calls);
    expect(writes).toHaveLength(2);
    expect(writes[1]).toEqual([
      '/panel/api/inbounds/update/43',
      expect.objectContaining({
        remark: 'New name',
        port: 31337,
        listen: '127.0.0.1',
        streamSettings: expect.stringContaining('"security":"none"'),
      }),
    ]);
    expect(writes[1][1]).not.toHaveProperty('siteAction');
  },
);
