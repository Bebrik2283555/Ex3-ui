import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Alert, Modal, Select, Space, Typography } from 'antd';

export type InboundSiteAction = 'create' | 'attach' | 'detach';

const THEMES = [
  { value: 'random', label: 'pages.inbounds.form.site.random' },
  { value: 'cinema', label: 'pages.inbounds.form.site.cinema' },
  { value: 'travel', label: 'pages.inbounds.form.site.travel' },
  { value: 'music', label: 'pages.inbounds.form.site.music' },
  { value: 'nature', label: 'pages.inbounds.form.site.nature' },
  { value: 'tech', label: 'pages.inbounds.form.site.tech' },
  { value: 'sport', label: 'pages.inbounds.form.site.sport' },
  { value: 'culture', label: 'pages.inbounds.form.site.culture' },
] as const;

type SiteTheme = (typeof THEMES)[number]['value'];

export type InboundSiteChange =
  | { siteAction: 'create'; siteTheme: SiteTheme }
  | { siteAction: 'attach' | 'detach' };

export interface InboundSiteDialogProps {
  action: InboundSiteAction;
  domain: string;
  isLast: boolean;
  saving: boolean;
  onSave: (change: InboundSiteChange) => void;
  onClose: () => void;
}

export default function InboundSiteDialog({
  action,
  domain,
  isLast,
  saving,
  onSave,
  onClose,
}: InboundSiteDialogProps) {
  const { t } = useTranslation();
  const id = useId();
  const [theme, setTheme] = useState<SiteTheme>('random');
  const description =
    action === 'create'
      ? t('pages.inbounds.form.site.createDescription')
      : action === 'attach'
        ? t('pages.inbounds.form.site.attachDescription', { domain })
        : isLast
          ? t('pages.inbounds.form.site.detachLastDescription')
          : t('pages.inbounds.form.site.detachDescription');
  const confirm =
    action === 'create'
      ? t('create')
      : action === 'attach'
        ? t('pages.inbounds.form.site.attach')
        : isLast
          ? t('pages.inbounds.form.site.detachLast')
          : t('pages.inbounds.form.site.detach');

  return (
    <Modal
      open
      title={t('pages.inbounds.form.site.title')}
      okText={confirm}
      cancelText={t('cancel')}
      okButtonProps={{ danger: action === 'detach' }}
      confirmLoading={saving}
      cancelButtonProps={{ disabled: saving }}
      closable={!saving}
      mask={{ closable: false }}
      onCancel={() => {
        if (!saving) onClose();
      }}
      onOk={() =>
        onSave(
          action === 'create' ? { siteAction: action, siteTheme: theme } : { siteAction: action },
        )
      }
    >
      <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
        <Space wrap>
          <Typography.Text type="secondary">{t('pages.inbounds.form.site.domain')}</Typography.Text>
          <Typography.Text strong>
            <bdi>{domain}</bdi>
          </Typography.Text>
        </Space>
        <Typography.Text>{description}</Typography.Text>
        {action === 'create' && (
          <>
            <Alert type="warning" showIcon title={t('pages.inbounds.form.site.portWarning')} />
            <Space orientation="vertical" size="small" style={{ width: '100%' }}>
              <label htmlFor={id}>{t('pages.inbounds.form.site.theme')}</label>
              <Select<SiteTheme>
                id={id}
                value={theme}
                options={THEMES.map(({ value, label }) => ({ value, label: t(label) }))}
                onChange={setTheme}
                style={{ width: '100%' }}
                disabled={saving}
              />
            </Space>
          </>
        )}
        <Typography.Text type="secondary">
          {t('pages.inbounds.form.site.saveWarning')}
        </Typography.Text>
      </Space>
    </Modal>
  );
}
