import { Form } from 'antd';
import { QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, waitFor } from '@testing-library/react';
import { FormProvider, useForm } from 'react-hook-form';
import { describe, expect, it } from 'vitest';

import { AntdRootConfig } from '@/i18n/AntdRootConfig';
import { ThemeProvider } from '@/hooks/useTheme';
import { createDefaultOlcrtcInboundSettings } from '@/lib/xray/inbound-defaults';
import SidecarFields, { extractVkAuthToken } from '@/pages/inbounds/form/protocols/sidecar';
import type { InboundFormValues } from '@/schemas/forms/inbound-form';
import {
  OlcrtcInboundSettingsSchema,
  OlcrtcSettingsSchema,
} from '@/schemas/protocols/inbound/sidecar';
import { makeTestQueryClient } from './test-utils';

function Harness({
  provider,
  transport = 'datachannel',
  authToken = '',
  iceLocalIp = '',
  onReady,
}: {
  provider: string;
  transport?: string;
  authToken?: string;
  iceLocalIp?: string;
  onReady?: (methods: ReturnType<typeof useForm<InboundFormValues>>) => void;
}) {
  const defaults = createDefaultOlcrtcInboundSettings();
  const methods = useForm<InboundFormValues>({
    defaultValues: {
      protocol: 'olcrtc',
      settings: {
        ...defaults,
        sidecar: {
          ...defaults.sidecar,
          provider: provider as never,
          transport: transport as never,
          authToken,
          iceLocalIp,
        },
      },
    } as unknown as InboundFormValues,
  });
  onReady?.(methods);
  return (
    <FormProvider {...methods}>
      <Form>
        <SidecarFields />
      </Form>
    </FormProvider>
  );
}

describe('Ghostlane olcRTC schema and defaults', () => {
  it('accepts all Ghostlane providers and DTLS/ICE/UDP fields', () => {
    const defaults = createDefaultOlcrtcInboundSettings();
    expect(OlcrtcInboundSettingsSchema.parse(defaults).sidecar.dtlsProfile).toBe('');

    for (const provider of [
      'jitsi',
      'telemost',
      'wbstream',
      'salutejazz',
      'vkcalls',
      'mtslink',
      'dion',
      'max',
      'ktalk',
    ] as const) {
      const parsed = OlcrtcSettingsSchema.parse({
        provider,
        authToken: provider === 'max' ? 'sess-key' : '',
        roomId: 'room-1',
        iceLocalIp: '198.51.100.2',
        dtlsProfile: 'chrome-linux-138-compat-v1',
        udpEnabled: true,
      });
      expect(parsed.provider).toBe(provider);
      expect(parsed.dtlsProfile).toBe('chrome-linux-138-compat-v1');
      expect(parsed.udpEnabled).toBe(true);
    }

    expect(OlcrtcSettingsSchema.safeParse({ provider: 'unknown-carrier' }).success).toBe(false);
    expect(OlcrtcSettingsSchema.safeParse({ dtlsProfile: 'unknown-dtls' }).success).toBe(false);
  });

  it('switches transport to supported fallback on provider or token change', async () => {
    const queryClient = makeTestQueryClient();
    const Wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>
        <AntdRootConfig>
          <ThemeProvider>{children}</ThemeProvider>
        </AntdRootConfig>
      </QueryClientProvider>
    );
    let formMethods: ReturnType<typeof useForm<InboundFormValues>> | undefined;
    const view = render(
      <Harness
        provider="vkcalls"
        transport="datachannel"
        onReady={(m) => {
          formMethods = m;
        }}
      />,
      { wrapper: Wrapper },
    );

    await waitFor(() => {
      expect(formMethods?.getValues('settings.sidecar.transport' as never)).toBe('vp8channel');
      expect(formMethods?.getValues('settings.sidecar.vkAuth' as never)).toBe('teams');
    });
    expect(view.queryByLabelText('Room / conference id')).toBeNull();
    expect(view.getByText('VK Teams (Rawline)')).toBeTruthy();
    expect(
      view.getByText(/refresh your subscription in Rawline.*import the new link/i),
    ).toBeTruthy();

    await act(async () => {
      formMethods?.setValue('settings.sidecar.vkAuth' as never, 'account' as never);
    });
    expect(view.getByLabelText('Room / conference id')).toBeTruthy();
    expect(view.queryByText(/refresh your subscription in Rawline/i)).toBeNull();
    expect(view.getByText(/different VK accounts/i)).toBeTruthy();
    expect(view.getByRole('button', { name: 'Sign in to VK account' })).toBeTruthy();
    const tokenInput = view.getByLabelText('Auth / account token');
    expect(tokenInput).toBeTruthy();

    fireEvent.change(tokenInput, {
      target: {
        value: 'https://oauth.vk.ru/blank.html#access_token=vk1.a.test999&expires_in=0&user_id=42',
      },
    });
    await waitFor(() => {
      expect(formMethods?.getValues('settings.sidecar.authToken' as never)).toBe('vk1.a.test999');
    });
    expect(extractVkAuthToken('remixsid=abc123; path=/')).toBe('remixsid=abc123; path=/');

    await act(async () => {
      formMethods?.setValue('settings.sidecar.authToken' as never, '' as never);
      formMethods?.setValue('settings.sidecar.provider' as never, 'wbstream' as never);
      formMethods?.setValue('settings.sidecar.transport' as never, 'datachannel' as never);
    });
    expect(view.getByLabelText('Auth / account token')).toBeTruthy();
    expect(view.queryByRole('button', { name: 'Sign in to VK account' })).toBeNull();
    await waitFor(() => {
      expect(formMethods?.getValues('settings.sidecar.transport' as never)).toBe('vp8channel');
    });

    await act(async () => {
      formMethods?.setValue('settings.sidecar.iceLocalIp' as never, '127.0.0.1' as never);
      await formMethods?.trigger('settings.sidecar.iceLocalIp' as never);
    });
    expect(view.getByText('Enter a valid unicast IPv4 address')).toBeTruthy();

    await act(async () => {
      formMethods?.setValue('settings.sidecar.provider' as never, 'dion' as never);
      formMethods?.setValue('settings.sidecar.transport' as never, 'datachannel' as never);
      formMethods?.setValue('settings.sidecar.roomId' as never, 'https://example.com/bad' as never);
    });
    await waitFor(() => {
      expect(formMethods?.getValues('settings.sidecar.transport' as never)).toBe('vp8channel');
    });
    await act(async () => {
      await formMethods?.trigger('settings.sidecar.roomId' as never);
    });
    expect(await view.findByText(/dion\.vc\/event\/<slug>/i)).toBeTruthy();

    await act(async () => {
      formMethods?.setValue('settings.sidecar.provider' as never, 'vkcalls' as never);
      formMethods?.setValue('settings.sidecar.vkAuth' as never, 'teams' as never);
    });
    expect(formMethods?.getValues('settings.sidecar.roomId' as never)).toBe('');
    expect(view.queryByLabelText('Room / conference id')).toBeNull();
  });
});
