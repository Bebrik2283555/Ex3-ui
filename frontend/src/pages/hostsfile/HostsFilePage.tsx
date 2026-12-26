import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Button,
  Card,
  Col,
  ConfigProvider,
  Form,
  Input,
  InputNumber,
  Layout,
  Modal,
  Result,
  Row,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd';
import type { TableColumnsType } from 'antd';
import {
  CheckCircleOutlined,
  CloseCircleOutlined,
  DownloadOutlined,
  FileTextOutlined,
  PlayCircleOutlined,
  SaveOutlined,
  SyncOutlined,
  ThunderboltOutlined,
  UndoOutlined,
} from '@ant-design/icons';

import { useTheme } from '@/hooks/useTheme';
import { selectTagRender } from '@/components/form';
import { usePageTitle } from '@/hooks/usePageTitle';
import { setMessageInstance } from '@/utils/messageBus';
import AppSidebar from '@/layouts/AppSidebar';
import {
  useHostsFile,
  useHostsFileMutations,
  useDnsResolverStatus,
  useDnsResolverMutations,
  type DnsResolverEntry,
  type DnsResolverSettings,
  type DnsServerScore,
  type DnsAvailability,
} from '@/api/queries/useSystemTools';

const { Text, Title } = Typography;

// ─── Hosts File Tab ──────────────────────────────────────────────────────────

function HostsFileTab() {
  const { t } = useTranslation();
  const { data, isLoading, isError, refetch } = useHostsFile();
  const { save, download } = useHostsFileMutations();
  const [content, setContent] = useState('');
  const [url, setUrl] = useState('');
  const [busy, setBusy] = useState(false);
  const [syncedFrom, setSyncedFrom] = useState<typeof data>(undefined);

  if (data && syncedFrom !== data) {
    setSyncedFrom(data);
    setContent(data.raw);
  }

  const columns: TableColumnsType<{ ip: string; domain: string }> = [
    {
      title: <Text type="secondary">{t('pages.hostsfile.colIp')}</Text>,
      dataIndex: 'ip',
      key: 'ip',
    },
    {
      title: <Text type="secondary">{t('pages.hostsfile.colDomain')}</Text>,
      dataIndex: 'domain',
      key: 'domain',
    },
  ];

  const runSave = async () => {
    setBusy(true);
    try {
      await save(content);
    } finally {
      setBusy(false);
      await refetch();
    }
  };

  const runDownload = async () => {
    setBusy(true);
    try {
      await download(url);
    } finally {
      setBusy(false);
      setUrl('');
      await refetch();
    }
  };

  if (isError && !data) {
    return <Result status="error" title={t('pages.hostsfile.getFailed')} />;
  }

  if (isLoading && !data) {
    return (
      <div style={{ display: 'flex', justifyContent: 'center', padding: '48px 0' }}>
        <Spin aria-live="off" />
      </div>
    );
  }

  return (
    <>
      <Card
        title={t('pages.hostsfile.editorTitle')}
        variant="borderless"
        style={{ marginBottom: 16 }}
      >
        <Input.TextArea
          aria-label={t('pages.hostsfile.editorTitle')}
          rows={14}
          value={content}
          onChange={(e) => setContent(e.target.value)}
          spellCheck={false}
          style={{ fontFamily: 'monospace' }}
        />
        <Button
          type="primary"
          icon={<SaveOutlined aria-hidden />}
          loading={busy}
          onClick={() => void runSave()}
          style={{ marginTop: 16 }}
        >
          {t('pages.hostsfile.saveBtn')}
        </Button>
      </Card>
      <Card
        title={t('pages.hostsfile.downloadTitle')}
        variant="borderless"
        style={{ marginBottom: 16 }}
      >
        <Space.Compact style={{ width: '100%' }}>
          <Input
            aria-label={t('pages.hostsfile.downloadTitle')}
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            placeholder={t('pages.hostsfile.downloadPlaceholder')}
            style={{ fontFamily: 'monospace' }}
          />
          <Button
            icon={<DownloadOutlined aria-hidden />}
            loading={busy}
            disabled={!url}
            onClick={() => void runDownload()}
          >
            {t('pages.hostsfile.downloadBtn')}
          </Button>
        </Space.Compact>
      </Card>
      {data && data.entries.length > 0 && (
        <Card title={t('pages.hostsfile.entriesTitle')} variant="borderless">
          <Table
            rowKey={(r) => `${r.ip} ${r.domain}`}
            columns={columns}
            dataSource={data.entries}
            size="small"
          />
        </Card>
      )}
    </>
  );
}

// ─── DNS Resolver Tab ────────────────────────────────────────────────────────

type MessageApi = ReturnType<typeof message.useMessage>[0];

function DnsResolverTab({ messageApi }: { messageApi: MessageApi }) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState<string | null>(null);
  const [domainsModalOpen, setDomainsModalOpen] = useState(false);
  const [domainsText, setDomainsText] = useState('');
  const [settingsForm] = Form.useForm<{ dnsServers: string[]; intervalHours: number }>();

  const { data: status, isLoading, isError, refetch } = useDnsResolverStatus(3000);
  const { saveSettings, saveDomains, resolve, testDns, checkAvailability } =
    useDnsResolverMutations();
  const [testResult, setTestResult] = useState<DnsServerScore[] | null>(null);
  const [testing, setTesting] = useState<'availability' | 'resolution' | null>(null);
  const [availability, setAvailability] = useState<DnsAvailability[] | null>(null);

  useEffect(() => {
    if (!status) return;
    // The status endpoint is polled; never overwrite values the operator is
    // editing, especially after disabling auto-update.
    if (settingsForm.isFieldsTouched()) return;
    settingsForm.setFieldsValue({
      dnsServers: status.dnsServers?.length ? status.dnsServers : [status.dnsServer],
      intervalHours: status.intervalHours,
    });
  }, [status, settingsForm]);

  const scores = testResult ?? status?.scores ?? [];
  const groups = Object.entries(status?.presets ?? {});
  const onTestDns = async (mode: 'availability' | 'resolution') => {
    const servers = settingsForm.getFieldValue('dnsServers') as string[] | undefined;
    if (!servers?.length) {
      void settingsForm.validateFields(['dnsServers']).catch(() => undefined);
      return;
    }
    setTesting(mode);
    setAvailability(null);
    setTestResult([]);
    try {
      if (mode === 'availability') {
        const res = await checkAvailability(servers);
        if (!res.success || !res.obj) {
          messageApi.error(res.msg || t('pages.dnsresolver.testFailed'));
          return;
        }
        setAvailability(res.obj);
        return;
      }
      const res = await testDns(servers);
      if (!res.success || !res.obj) {
        messageApi.error(res.msg || t('pages.dnsresolver.testFailed'));
        return;
      }
      setTestResult(res.obj);
      if (!res.obj.some((row) => row.verified > 0))
        messageApi.error(t('pages.dnsresolver.testFailed'));
    } catch {
      messageApi.error(t('pages.dnsresolver.testFailed'));
    } finally {
      setTesting(null);
    }
  };

  const onResetToDefaultDomains = () => {
    if (status?.defaultDomains && status.defaultDomains.length > 0) {
      setDomainsText(status.defaultDomains.join('\n'));
    }
  };

  const onToggleEnabled = async (enabled: boolean) => {
    if (!status) return;
    setBusy('toggle');
    try {
      const payload: DnsResolverSettings = {
        enabled,
        dnsServer: status.dnsServer,
        dnsServers: status.dnsServers?.length ? status.dnsServers : [status.dnsServer],
        intervalHours: status.intervalHours,
        domains: status.domains,
      };
      await saveSettings(payload);
    } finally {
      setBusy(null);
      await refetch();
    }
  };

  const onSaveSettings = async () => {
    try {
      const values = await settingsForm.validateFields();
      setBusy('settings');
      try {
        const payload: DnsResolverSettings = {
          enabled: status?.enabled ?? false,
          dnsServer: values.dnsServers[0].trim(),
          dnsServers: values.dnsServers,
          intervalHours: Number(values.intervalHours),
          domains: status?.domains ?? [],
        };
        const result = await saveSettings(payload);
        if (result.success) {
          setTestResult(null);
          setAvailability(null);
        }
      } finally {
        setBusy(null);
        await refetch();
      }
    } catch {
      // validation error
    }
  };

  const onOpenDomainsModal = () => {
    setDomainsText((status?.domains ?? []).join('\n'));
    setDomainsModalOpen(true);
  };

  const onSaveDomains = async () => {
    setBusy('domains');
    try {
      const parsed = domainsText
        .split('\n')
        .map((s) => s.trim())
        .filter((s) => s.length > 0 && !s.startsWith('#'));
      await saveDomains(parsed);
      setTestResult(null);
      setAvailability(null);
      setDomainsModalOpen(false);
    } finally {
      setBusy(null);
      await refetch();
    }
  };

  const onResolveNow = async () => {
    setBusy('resolve');
    try {
      await resolve();
      setTestResult(null);
      setAvailability(null);
    } finally {
      setBusy(null);
      await refetch();
    }
  };

  const entryColumns: TableColumnsType<DnsResolverEntry> = [
    {
      title: <Text type="secondary">{t('pages.dnsresolver.colIp')}</Text>,
      dataIndex: 'ip',
      key: 'ip',
      render: (ip: string) =>
        ip ? <Tag color="geekblue">{ip}</Tag> : <Text type="secondary">—</Text>,
    },
    {
      title: <Text type="secondary">{t('pages.dnsresolver.colDomain')}</Text>,
      dataIndex: 'domain',
      key: 'domain',
      render: (domain: string) => <Text strong>{domain}</Text>,
    },
    {
      title: t('pages.dnsresolver.source'),
      dataIndex: 'server',
      key: 'server',
      render: (server?: string) => (
        <Text style={{ overflowWrap: 'anywhere' }}>{server || '\u2014'}</Text>
      ),
    },
    {
      title: <Text type="secondary">{t('pages.dnsresolver.colStatus')}</Text>,
      dataIndex: 'status',
      key: 'status',
      render: (st: string, row: DnsResolverEntry) => {
        const tag =
          st === 'OK' ? (
            <Tag color="green" icon={<CheckCircleOutlined aria-hidden />}>
              OK
            </Tag>
          ) : st === 'STALE' ? (
            <Tag color="orange" icon={<SyncOutlined aria-hidden />}>
              STALE
            </Tag>
          ) : (
            <Tag color="red" icon={<CloseCircleOutlined aria-hidden />}>
              {st}
            </Tag>
          );
        // Region and handshake time come from the post-resolution probe, so the
        // operator can see why an address was picked or rejected.
        const details = [row.region, row.latencyMs ? `${row.latencyMs} ms` : '']
          .filter(Boolean)
          .join(' · ');
        return (
          <Space orientation="vertical" size={2}>
            {row.error ? <Tooltip title={row.error}>{tag}</Tooltip> : tag}
            {details && (
              <Text type="secondary" style={{ fontSize: 12 }}>
                {details}
              </Text>
            )}
          </Space>
        );
      },
    },
  ];

  if (isError && !status) {
    return <Result status="error" title={t('pages.dnsresolver.statusCard')} />;
  }

  if (isLoading && !status) {
    return (
      <div style={{ display: 'flex', justifyContent: 'center', padding: '48px 0' }}>
        <Spin aria-live="off" />
      </div>
    );
  }

  return (
    <>
      {/* Status Card */}
      <Card
        title={t('pages.dnsresolver.statusCard')}
        variant="borderless"
        style={{ marginBottom: 16 }}
      >
        <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
          <Space wrap size="large" align="center">
            <Space align="center">
              <Text strong>{t('pages.dnsresolver.autoUpdateLabel')}:</Text>
              <Switch
                aria-label={t('pages.dnsresolver.autoUpdateLabel')}
                checked={status?.enabled ?? false}
                loading={busy === 'toggle'}
                onChange={(checked) => void onToggleEnabled(checked)}
              />
            </Space>
            {status?.running ? (
              <Tag icon={<SyncOutlined aria-hidden spin />} color="processing">
                {t('pages.dnsresolver.statusRunning')}
              </Tag>
            ) : status?.enabled ? (
              <Tag color="green" icon={<CheckCircleOutlined aria-hidden />}>
                {t('pages.dnsresolver.statusActive')}
              </Tag>
            ) : (
              <Tag color="default" icon={<CloseCircleOutlined aria-hidden />}>
                {t('pages.dnsresolver.statusDisabled')}
              </Tag>
            )}
            <Tag color="blue">
              {t('pages.dnsresolver.domainsCount')}: {status?.domains?.length ?? 0}
            </Tag>
            {status?.lastRun && (
              <Tag color="purple">
                {t('pages.dnsresolver.lastUpdate')}: {status.lastRun}
              </Tag>
            )}
            {status?.lastResult && (
              <Tag color={status.lastError ? 'orange' : 'cyan'}>{status.lastResult}</Tag>
            )}
          </Space>

          <Space wrap>
            <Button
              type="primary"
              icon={<PlayCircleOutlined aria-hidden />}
              loading={busy === 'resolve' || status?.running}
              onClick={() => void onResolveNow()}
            >
              {t('pages.dnsresolver.resolveNowBtn')}
            </Button>
            <Button icon={<FileTextOutlined aria-hidden />} onClick={onOpenDomainsModal}>
              {t('pages.dnsresolver.changeDomainsBtn')}
            </Button>
          </Space>
        </Space>
      </Card>

      {/* Settings Card */}
      <Card
        title={t('pages.dnsresolver.settingsCard')}
        variant="borderless"
        style={{ marginBottom: 16 }}
      >
        <Form form={settingsForm} layout="vertical">
          <Row gutter={[16, 16]}>
            <Col xs={24} md={16}>
              <Form.Item
                name="dnsServers"
                label={t('pages.dnsresolver.dnsServerLabel')}
                extra={t('pages.dnsresolver.dnsServerHint')}
                rules={[{ required: true, type: 'array', min: 1, max: 8 }]}
              >
                <Select
                  mode="tags"
                  tagRender={selectTagRender}
                  maxCount={8}
                  disabled={!!testing}
                  allowClear
                  tokenSeparators={[',', ' ', '\n']}
                  onChange={() => {
                    setTestResult([]);
                    setAvailability(null);
                  }}
                  aria-label={t('pages.dnsresolver.dnsServerLabel')}
                  options={groups.map(([name, servers]) => ({
                    label: name === 'doh' ? 'DNS over HTTPS' : 'UDP',
                    options: servers.map((value) => ({ label: value, value })),
                  }))}
                />
              </Form.Item>
            </Col>
            <Col xs={24} md={8}>
              <Form.Item
                name="intervalHours"
                label={t('pages.dnsresolver.intervalLabel')}
                extra={t('pages.dnsresolver.intervalHint')}
                rules={[{ required: true }]}
              >
                <InputNumber min={1} max={168} placeholder="12" style={{ width: '100%' }} />
              </Form.Item>
            </Col>
          </Row>
          <Space orientation="vertical" size="middle">
            <Space wrap>
              <Button
                icon={<ThunderboltOutlined aria-hidden />}
                loading={testing === 'availability'}
                disabled={!!busy || testing === 'resolution'}
                onClick={() => void onTestDns('availability')}
              >
                {t('pages.dnsresolver.testDnsBtn')}
              </Button>
              <Button
                icon={<SyncOutlined aria-hidden />}
                loading={testing === 'resolution'}
                disabled={!!busy || testing === 'availability' || !!status?.running}
                onClick={() => void onTestDns('resolution')}
              >
                {t('pages.dnsresolver.testResolutionBtn')}
              </Button>
            </Space>
            <Button
              type="primary"
              disabled={!!testing}
              icon={<SaveOutlined aria-hidden />}
              loading={busy === 'settings'}
              onClick={() => void onSaveSettings()}
            >
              {t('pages.dnsresolver.saveSettingsBtn')}
            </Button>
          </Space>
          {availability && (
            <div role="status" style={{ marginTop: 16 }}>
              {availability.map((row) => (
                <div key={row.server} style={{ marginBottom: 6, overflowWrap: 'anywhere' }}>
                  <Tag color={row.success ? 'green' : 'red'}>
                    {row.success
                      ? t('pages.dnsresolver.testSuccess', { latency: row.latencyMs })
                      : t('pages.dnsresolver.testFailed')}
                  </Tag>
                  <Text>{row.server}</Text>
                </div>
              ))}
            </div>
          )}
          {scores.length > 0 && (
            <Table<DnsServerScore>
              style={{ marginTop: 16 }}
              title={() =>
                testResult ? t('pages.dnsresolver.preview') : t('pages.dnsresolver.lastRunScores')
              }
              rowKey="server"
              dataSource={scores}
              size="small"
              pagination={false}
              scroll={{ x: 540 }}
              columns={[
                {
                  title: t('pages.dnsresolver.source'),
                  dataIndex: 'server',
                  render: (s: string) => <Text style={{ overflowWrap: 'anywhere' }}>{s}</Text>,
                },
                {
                  title: t('pages.dnsresolver.verified'),
                  render: (_, row) => (
                    <Tag color={row.verified ? 'green' : 'red'}>
                      {row.verified}/{row.total}
                    </Tag>
                  ),
                },
                { title: t('pages.dnsresolver.selected'), dataIndex: 'selected' },
                {
                  title: t('pages.dnsresolver.handshake'),
                  render: (_, row) => (row.verified ? String(row.latencyMs) + ' ms' : '\u2014'),
                },
              ]}
            />
          )}
        </Form>
      </Card>

      {/* Resolved Entries Table */}
      {status && status.entries && status.entries.length > 0 && (
        <Card title={t('pages.dnsresolver.resolvedDomainsTable')} variant="borderless">
          <Table
            rowKey={(r) => r.domain}
            columns={entryColumns}
            dataSource={status.entries}
            scroll={{ x: 650 }}
            size="small"
            pagination={{ pageSize: 15, showSizeChanger: true }}
          />
        </Card>
      )}

      {/* Modal: Edit domains for resolve (Zapret lists style) */}
      <Modal
        open={domainsModalOpen}
        title={t('pages.dnsresolver.changeDomainsTitle')}
        onOk={() => void onSaveDomains()}
        onCancel={() => setDomainsModalOpen(false)}
        okText={t('save')}
        cancelText={t('cancel')}
        confirmLoading={busy === 'domains'}
        width={600}
      >
        <Text type="secondary" style={{ display: 'block', marginBottom: 12 }}>
          {t('pages.dnsresolver.changeDomainsHint')}
        </Text>
        <Input.TextArea
          aria-label={t('pages.dnsresolver.changeDomainsBtn')}
          rows={14}
          value={domainsText}
          onChange={(e) => setDomainsText(e.target.value)}
          placeholder={`chatgpt.com\napi.openai.com\nclaude.ai\ngemini.google.com\naistudio.google.com`}
          style={{ fontFamily: 'monospace', whiteSpace: 'pre' }}
          spellCheck={false}
        />
        <div
          style={{
            marginTop: 8,
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
          }}
        >
          <Button
            size="small"
            icon={<UndoOutlined aria-hidden />}
            onClick={onResetToDefaultDomains}
          >
            {t('pages.dnsresolver.resetDefaultsBtn')}
          </Button>
          <Text type="secondary">
            {t('pages.dnsresolver.domainsCount')}:{' '}
            {
              domainsText
                .split('\n')
                .filter((s) => s.trim().length > 0 && !s.trim().startsWith('#')).length
            }
          </Text>
        </div>
      </Modal>
    </>
  );
}

// ─── Main Page Shell ─────────────────────────────────────────────────────────

type TabKey = 'hostsfile' | 'dnsresolver';

export default function HostsFilePage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const [messageApi, messageContextHolder] = message.useMessage();
  useEffect(() => {
    setMessageInstance(messageApi);
  }, [messageApi]);
  usePageTitle();

  const [activeTab, setActiveTab] = useState<TabKey>('hostsfile');

  const pageClass = useMemo(() => {
    const c = ['hostsfile-page'];
    if (isDark) c.push('is-dark');
    if (isUltra) c.push('is-ultra');
    return c.join(' ');
  }, [isDark, isUltra]);

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Title level={3}>{t('menu.hostsFile')}</Title>
            <Text type="secondary" style={{ display: 'block', marginBottom: 16 }}>
              {activeTab === 'hostsfile' ? t('pages.hostsfile.desc') : t('pages.dnsresolver.desc')}
            </Text>
            <Tabs
              activeKey={activeTab}
              onChange={(k) => setActiveTab(k as TabKey)}
              items={[
                { key: 'hostsfile', label: t('pages.hostsfile.tabHosts') },
                { key: 'dnsresolver', label: t('pages.dnsresolver.tabDnsResolver') },
              ]}
              style={{ marginBottom: 16 }}
            />
            {activeTab === 'hostsfile' ? (
              <HostsFileTab />
            ) : (
              <DnsResolverTab messageApi={messageApi} />
            )}
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
