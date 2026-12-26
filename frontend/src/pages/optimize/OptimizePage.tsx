import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Button,
  Card,
  Checkbox,
  ConfigProvider,
  Divider,
  InputNumber,
  Layout,
  Result,
  Row,
  Col,
  Select,
  Space,
  Spin,
  Table,
  Typography,
  message,
} from 'antd';
import { CheckCircleOutlined, CloseCircleOutlined, ThunderboltOutlined } from '@ant-design/icons';

import { useTheme } from '@/hooks/useTheme';
import { usePageTitle } from '@/hooks/usePageTitle';
import { selectTagRender } from '@/components/form';
import { setMessageInstance } from '@/utils/messageBus';
import AppSidebar from '@/layouts/AppSidebar';
import { useOptimizeStatus, useOptimizeMutations } from '@/api/queries/useSystemTools';
import type { DNSBenchmarkResolver } from '@/generated/types';

const { Text, Title } = Typography;
const DEFAULT_DNS_RESOLVERS = ['1.1.1.1', '1.0.0.1'];
const DNS_OPTIONS = [...DEFAULT_DNS_RESOLVERS, '8.8.8.8', '8.8.4.4'];

export default function OptimizePage() {
  const { t, i18n } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const [messageApi, messageContextHolder] = message.useMessage();
  useEffect(() => {
    setMessageInstance(messageApi);
  }, [messageApi]);
  usePageTitle();

  const { data: status, isLoading, isError } = useOptimizeStatus();
  const { apply, revert, benchmark } = useOptimizeMutations();
  const [dns, setDns] = useState(true);
  const [bbr, setBbr] = useState(true);
  const [tcp, setTcp] = useState(true);
  const [swap, setSwap] = useState(false);
  const [swapSize, setSwapSize] = useState(1024);
  const [dnsSelection, setDnsSelection] = useState<string[] | null>(null);
  const busy = apply.isPending || revert.isPending || benchmark.isPending;

  const allApplied = !isError && status?.bbrEnabled && status.tcpBufferTuned && status.dnsSet;
  const appliedDnsResolvers = status?.dnsSet ? status.dnsResolvers : null;
  const dnsResolvers =
    dnsSelection ?? (appliedDnsResolvers?.length ? appliedDnsResolvers : DEFAULT_DNS_RESOLVERS);
  const dnsOptions = [
    ...new Set([
      ...(benchmark.data?.results.map(({ resolver }) => resolver) ?? []),
      ...DNS_OPTIONS,
    ]),
  ].map((resolver) => ({ value: resolver, label: resolver }));

  const pageClass = useMemo(() => {
    const c = ['optimize-page'];
    if (isDark) c.push('is-dark');
    if (isUltra) c.push('is-ultra');
    return c.join(' ');
  }, [isDark, isUltra]);

  const runApply = () =>
    apply.mutate(
      { dns, bbr, tcp, swap, swapSize, dnsResolvers },
      {
        onSuccess: () => messageApi.success(t('pages.optimize.applySuccess')),
        onError: (err) => messageApi.error(err.message || t('pages.optimize.applyFailed')),
      },
    );

  const runRevert = () =>
    revert.mutate(undefined, {
      onSuccess: () => messageApi.success(t('pages.optimize.revertSuccess')),
      onError: (err) => messageApi.error(err.message || t('pages.optimize.revertFailed')),
    });

  const runDnsBenchmark = async () => {
    try {
      const result = await benchmark.mutateAsync();
      if (result.recommended.length > 0) setDnsSelection(result.recommended);
    } catch {
      messageApi.error(t('pages.optimize.benchmarkDnsFailed'));
    }
  };

  const renderStatus = () => {
    if (!status) return null;
    if (!status.platformSupported) {
      return <Result status="warning" title={status.error || t('pages.optimize.notSupported')} />;
    }
    const item = (label: string, ok: boolean) => (
      <Col xs={24} sm={12} md={8} role="group" aria-label={label}>
        <Space>
          {ok ? (
            <CheckCircleOutlined aria-label={t('enabled')} style={{ color: '#52c41a' }} />
          ) : (
            <CloseCircleOutlined aria-label={t('disabled')} style={{ color: '#ff4d4f' }} />
          )}
          <Text>{label}</Text>
        </Space>
      </Col>
    );
    return (
      <Row gutter={[16, 12]} aria-live="polite">
        {item(t('pages.optimize.bbr'), status.bbrEnabled)}
        {item(t('pages.optimize.tcpBuffer'), status.tcpBufferTuned)}
        {item(
          `${t('pages.optimize.swap')} (${status.swapSizeMiB} MiB)`,
          status.swapEnabled && status.swapActive,
        )}
        {item(
          `${t('pages.optimize.dns')} (${status.dnsResolvers?.join(', ') ?? ''})`,
          status.dnsSet,
        )}
      </Row>
    );
  };

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Spin aria-live="off" spinning={isLoading && !!status}>
              <Title level={3}>{t('menu.optimize')}</Title>
              <Text type="secondary" style={{ display: 'block', marginBottom: 24 }}>
                {t('pages.optimize.desc')}
              </Text>

              {isError && !status ? (
                <Result status="error" title={t('pages.optimize.loadFailed')} />
              ) : !status ? (
                <div style={{ display: 'flex', justifyContent: 'center', padding: '48px 0' }}>
                  <Spin aria-live="off" />
                </div>
              ) : (
                <>
                  <Card
                    title={t('pages.optimize.currentState')}
                    variant="borderless"
                    style={{ marginBottom: 16 }}
                  >
                    {isError ? (
                      <Alert type="error" title={t('pages.optimize.loadFailed')} />
                    ) : (
                      renderStatus()
                    )}
                  </Card>

                  <Card
                    title={
                      <>
                        <ThunderboltOutlined aria-hidden />{' '}
                        {allApplied
                          ? t('pages.optimize.allApplied')
                          : t('pages.optimize.applyTitle')}
                      </>
                    }
                    variant="borderless"
                    style={{ marginBottom: 16 }}
                  >
                    {allApplied ? (
                      <Result
                        status="success"
                        title={t('pages.optimize.allApplied')}
                        subTitle={
                          status.swapEnabled && status.swapActive
                            ? t('pages.optimize.allAppliedWithSwapDesc')
                            : t('pages.optimize.allAppliedDesc')
                        }
                        extra={
                          <Button
                            danger
                            disabled={busy}
                            loading={revert.isPending}
                            onClick={runRevert}
                          >
                            {t('pages.optimize.revert')}
                          </Button>
                        }
                      />
                    ) : (
                      <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
                        <Space wrap>
                          <Checkbox
                            checked={dns}
                            disabled={benchmark.isPending}
                            onChange={(e) => setDns(e.target.checked)}
                          >
                            {t('pages.optimize.dnsOption')}
                          </Checkbox>
                          <Button
                            size="small"
                            className="optimize-dns-benchmark"
                            disabled={!dns || busy || !status.platformSupported}
                            loading={benchmark.isPending}
                            onClick={() => void runDnsBenchmark()}
                          >
                            {t('pages.optimize.benchmarkDns')}
                          </Button>
                        </Space>
                        {dns && (
                          <Select
                            aria-label={t('pages.optimize.dnsOption')}
                            mode="tags"
                            tagRender={selectTagRender}
                            style={{ width: '100%', maxWidth: 420 }}
                            value={dnsResolvers}
                            placeholder="1.1.1.1, 1.0.0.1"
                            disabled={benchmark.isPending}
                            onChange={(values: string[]) => setDnsSelection(values.slice(0, 3))}
                            options={dnsOptions}
                          />
                        )}
                        {dns && benchmark.data && (
                          <Space orientation="vertical" size="small" style={{ width: '100%' }}>
                            {benchmark.data.recommended.length === 0 ? (
                              <Alert
                                type="warning"
                                title={t('pages.optimize.benchmarkDnsNoResults')}
                              />
                            ) : (
                              benchmark.data.recommended.length === dnsResolvers.length &&
                              benchmark.data.recommended.every(
                                (resolver, index) => resolver === dnsResolvers[index],
                              ) && (
                                <Alert
                                  type="info"
                                  title={t('pages.optimize.benchmarkDnsSelected', {
                                    resolvers: benchmark.data.recommended.join(', '),
                                  })}
                                />
                              )
                            )}
                            <Text type="secondary">
                              {t('pages.optimize.benchmarkDnsDomains')}{' '}
                              <bdi>{benchmark.data.domains.join(', ')}</bdi>
                            </Text>
                            <Table<DNSBenchmarkResolver>
                              size="small"
                              rowKey="resolver"
                              pagination={false}
                              scroll={{ x: 460 }}
                              dataSource={benchmark.data.results}
                              columns={[
                                {
                                  title: t('pages.optimize.benchmarkDnsServer'),
                                  dataIndex: 'resolver',
                                  render: (resolver: string) => <bdi>{resolver}</bdi>,
                                },
                                {
                                  title: t('pages.optimize.benchmarkDnsCoverage'),
                                  render: (_, entry) => (
                                    <Space orientation="vertical" size={0}>
                                      <bdi>
                                        {entry.resolved.length}/{benchmark.data?.domains.length}
                                      </bdi>
                                      {entry.resolved.length > 0 && (
                                        <Text type="secondary">
                                          <bdi>{entry.resolved.join(', ')}</bdi>
                                        </Text>
                                      )}
                                    </Space>
                                  ),
                                },
                                {
                                  title: t('pages.optimize.benchmarkDnsLatency'),
                                  render: (_, entry) =>
                                    entry.averageMs == null
                                      ? '—'
                                      : t('pages.optimize.benchmarkDnsMs', {
                                          ms: new Intl.NumberFormat(i18n.resolvedLanguage, {
                                            maximumFractionDigits: 1,
                                          }).format(entry.averageMs),
                                        }),
                                },
                              ]}
                            />
                          </Space>
                        )}
                        <Checkbox checked={bbr} onChange={(e) => setBbr(e.target.checked)}>
                          {t('pages.optimize.bbrOption')}
                        </Checkbox>
                        <Checkbox checked={tcp} onChange={(e) => setTcp(e.target.checked)}>
                          {t('pages.optimize.tcpOption')}
                        </Checkbox>
                        <Space>
                          <Checkbox checked={swap} onChange={(e) => setSwap(e.target.checked)}>
                            {t('pages.optimize.swapOption')}
                          </Checkbox>
                          {swap && (
                            <InputNumber
                              aria-label={t('pages.optimize.swapOption')}
                              min={64}
                              step={128}
                              value={swapSize}
                              onChange={(v) => setSwapSize(Number(v) || 0)}
                              addonAfter="MiB"
                            />
                          )}
                        </Space>
                        <Divider style={{ margin: '8px 0' }} />
                        <Space>
                          <Button
                            type="primary"
                            disabled={busy}
                            loading={apply.isPending}
                            onClick={runApply}
                          >
                            {t('pages.optimize.apply')}
                          </Button>
                          <Button
                            danger
                            disabled={busy}
                            loading={revert.isPending}
                            onClick={runRevert}
                          >
                            {t('pages.optimize.revert')}
                          </Button>
                        </Space>
                      </Space>
                    )}
                  </Card>
                </>
              )}
            </Spin>
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
