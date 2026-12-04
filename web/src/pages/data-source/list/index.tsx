import { CheckCircleFilled, CloseCircleFilled, DatabaseOutlined, EllipsisOutlined, ExclamationCircleOutlined, FilterOutlined, MinusCircleOutlined, PlusOutlined, SyncOutlined, WarningFilled } from '@ant-design/icons';
import PageHeaderTitle from '@/components/stateless/common/PageHeaderTitle';
import { formatDate } from '@/components/DateTime';
import { Avatar, Button, Dropdown, Switch, Table, Tooltip, message } from 'antd';
import type { MenuProps, TableColumnsType, TableProps } from 'antd';
import Search from 'antd/es/input/Search';

import type { IntegratedStoreModalRef } from '@/components/common/IntegratedStoreModal';
import InfiniIcon from '@/components/common/icon';
import { GoogleDriveSVG, HugoSVG, NotionSVG, YuqueSVG } from '@/components/icons';
import useQueryParams from '@/hooks/common/queryParams';
import { deleteDatasource, fetchDataSourceList, getConnectorByIDs, updateDatasource } from '@/service/api';
import { triggerDatasourceSync } from '@/service/api/data-source';
import { fetchSyncStatus } from '@/service/api/search-ops';
import type { SyncRunState, SyncStatusItem } from '@/service/api/search-ops';
import { formatESSearchResult } from '@/service/request/es';
import { Api } from '@/types/api';

type Datasource = Api.Datasource.Datasource;

const TYPES = {
  google_drive: {
    icon: GoogleDriveSVG,
    name: 'Google Drive'
  },
  hugo_site: {
    icon: HugoSVG,
    name: 'Hugo Site'
  },
  notion: {
    icon: NotionSVG,
    name: 'Notion'
  },
  yuque: {
    icon: YuqueSVG,
    name: 'Yuque'
  }
};

export function Component() {
  const [queryParams, setQueryParams] = useQueryParams();

  const { t } = useTranslation();

  const { addSharesToData, isEditorOwner, hasEdit, hasView, isResourceShare } = useResource();
  const resourceType = 'datasource';
  const resourceCategoryType = 'connector';

  const { hasAuth } = useAuth();

  const permissions = {
    read: hasAuth('coco#datasource/read'),
    readConnector: hasAuth('coco#connector/read'),
    create: hasAuth('coco#datasource/create'),
    update: hasAuth('coco#datasource/update'),
    delete: hasAuth('coco#datasource/delete')
  };

  const { scrollConfig, tableWrapperRef } = useTableScroll();

  const nav = useNavigate();

  const onMenuClick = ({ key, record }: any) => {
    switch (key) {
      case '1':
        window?.$modal?.confirm({
          content: t('page.datasource.delete.confirm'),
          icon: <ExclamationCircleOutlined />,
          onCancel() {},
          onOk() {
            // delete datasource by datasource id
            deleteDatasource(record.id).then(res => {
              if (res.data?.result === 'deleted') {
                message.success(t('common.deleteSuccess'));
              }
              // reload data
              setQueryParams(old => {
                return {
                  ...old,
                  t: new Date().valueOf()
                };
              });
            });
          },
          title: t('common.tip')
        });

        break;
      case '2':
        nav(`/data-source/edit/${record.id}`, { state: record });
        break;
      case '3':
        // 立即同步（P2-2）：POST /datasource/:id/_sync
        setSyncingId(record.id);
        triggerDatasourceSync(record.id)
          .then(() => {
            message.success(t('page.datasource.new.labels.immediate_sync', 'Sync triggered'));
            setQueryParams(old => ({ ...old, t: new Date().valueOf() }));
          })
          .catch(() => {
            message.error(t('common.modifyFailed', 'Sync trigger failed'));
          })
          .finally(() => setSyncingId(undefined));
        break;
    }
  };
  const onSyncEnabledChange = (value: boolean, record: Datasource) => {
    setLoading(true);

    // Ensure we preserve all existing sync configuration values
    const currentSync = record.sync || {
      enabled: false,
      interval: '1h',
      strategy: 'interval'
    };

    // Ensure all required fields are present
    const completeSync = {
      enabled: currentSync.enabled || false,
      interval: currentSync.interval || '1h',
      strategy: currentSync.strategy || 'interval'
    };

    // Create the updated sync config, preserving existing values
    const updatedSync = {
      ...completeSync,
      enabled: value
    };

    updateDatasource(record.id, {
      ...record,
      sync: updatedSync
    })
      .then(res => {
        if (res.data?.result === 'updated') {
          message.success(t('common.updateSuccess'));
        }
        // reload data
        setQueryParams(old => {
          return {
            ...old,
            t: new Date().valueOf()
          };
        });
      })
      .catch(err => {
        console.error('Sync update failed:', err);
        message.error(t('common.updateFailed'));
      })
      .finally(() => {
        setLoading(false);
      });
  };

  const onEnabledChange = (value: boolean, record: Datasource) => {
    setLoading(true);
    updateDatasource(record.id, {
      ...record,
      enabled: value
    })
      .then(res => {
        if (res.data?.result === 'updated') {
          message.success(t('common.updateSuccess'));
        }
        // reload data
        setQueryParams(old => {
          return {
            ...old,
            t: new Date().valueOf()
          };
        });
      })
      .finally(() => {
        setLoading(false);
      });
  };
  // 同步状态图标：数据源列表里的紧凑版（语义与文案同 search-ops），
  // 悬停 Tooltip 展示完整详情（时间 + 状态 + 进度 + 对账结果）
  const syncRunStateText = (run: SyncRunState) => {
    if (run.stale) return t('page.searchOps.syncStale');
    if (run.state === 'running') return t('page.searchOps.syncRunning');
    if (run.state === 'completed') return t('page.searchOps.syncCompleted');
    if (run.state === 'superseded') return t('page.searchOps.syncSuperseded');
    return run.state;
  };

  const syncRunIcon = (run: SyncRunState) => {
    const r = run.reconcile;
    if (run.stale) return <CloseCircleFilled style={{ color: 'var(--ant-color-error)' }} />;
    if (r?.warning === 'mass_deletion') return <WarningFilled style={{ color: 'var(--ant-color-error)' }} />;
    if (r?.warning === 'empty_source') return <WarningFilled style={{ color: 'var(--ant-color-warning)' }} />;
    if (run.state === 'running') return <SyncOutlined spin style={{ color: 'var(--ant-color-info)' }} />;
    if (run.state === 'completed') return <CheckCircleFilled style={{ color: 'var(--ant-color-success)' }} />;
    if (run.state === 'superseded') return <WarningFilled style={{ color: 'var(--ant-color-warning)' }} />;
    return <MinusCircleOutlined style={{ color: 'var(--ant-color-text-quaternary)' }} />;
  };

  const syncRunReconcile = (run: SyncRunState) => {
    const r = run.reconcile;
    if (!r) return null;
    if (r.warning === 'empty_source') {
      return <div>{t('page.searchOps.reconcileEmptySource')}</div>;
    }
    if (r.warning === 'mass_deletion') {
      const pct = r.engine > 0 ? Math.round((r.missing / r.engine) * 100) : 0;
      return <div>{t('page.searchOps.reconcileMassDeletion', { percent: String(pct), missing: String(r.missing), engine: String(r.engine) })}</div>;
    }
    return null;
  };

  const syncRunDetail = (run: SyncRunState) => {
    const ts = run.finished_at || run.updated_at || run.started_at;
    return (
      <div className="flex flex-col gap-4px text-left">
        <div className="whitespace-nowrap">{syncRunStateText(run)} · {formatDate(ts)}</div>
        {syncRunReconcile(run)}
        {run.reconcile && run.reconcile.marked > 0 ? (
          <div>{t('page.searchOps.reconcileMarkedTag', { marked: String(run.reconcile.marked) })}</div>
        ) : null}
      </div>
    );
  };

  const columns: TableColumnsType<Datasource> = [
    {
      dataIndex: 'name',
      minWidth: 220,
      ellipsis: true,
      render: (value: string, record: Datasource) => {
        let iconSrc = record.icon;
        if (!iconSrc && data.connectors) {
          iconSrc = data.connectors[record.connector.id]?.icon;
        }

        const isShare = isResourceShare(record);

        let shareIcon;

        if (isShare) {
          shareIcon = (
            <div className='flex-shrink-0 flex-grow-0'>
              <SvgIcon
                className='text-#999'
                localIcon='share'
              />
            </div>
          );
        }

        return (
          <div className='flex items-center gap-1'>
            {iconSrc && (
              <IconWrapper className='h-20px w-20px flex-shrink-0 flex-grow-0 flex-basis-auto'>
                <InfiniIcon
                  height='1em'
                  src={iconSrc}
                  width='1em'
                />
              </IconWrapper>
            )}
            {permissions.read && permissions.readConnector ? (
              <a
                className='ant-table-cell-ellipsis max-w-240px cursor-pointer text-[var(--ant-color-link)]'
                onClick={() =>
                  nav(`/data-source/detail/${record.id}${isEditorOwner(record) ? '' : '?view=list'}`, {
                    state: { connector_id: record.connector?.id || '', datasource_name: record.name }
                  })
                }
              >
                {value}
              </a>
            ) : (
              <span className='ant-table-cell-ellipsis max-w-240px'>{value}</span>
            )}
            {shareIcon}
          </div>
        );
      },
      title: t('page.datasource.columns.name')
    },
    {
      dataIndex: 'owner',
      minWidth: 110,
      title: t('page.datasource.labels.owner'),
      render: (value, record) => {
        if (!value) return '-';
        return (
          <div className='flex overflow-hidden'>
            <Avatar.Group
              max={{ count: 1 }}
              size='small'
            >
              <AvatarLabel
                data={value}
                showCard={true}
              />
            </Avatar.Group>
          </div>
        );
      }
    },
    {
      dataIndex: 'shares',
      minWidth: 110,
      title: t('page.datasource.labels.shares'),
      render: (value, record) => {
        if (!value) return '-';
        const connector = data.connectors?.[record.connector?.id]
        if (connector?.path_hierarchy) return '-'
        return (
          <Shares
            record={record}
            title={record.name}
            resource={{
              resource_category_type: resourceCategoryType,
              resource_category_id: record.connector?.id,
              resource_type: resourceType,
              resource_id: record.id
            }}
            onSuccess={() => fetchData()}
          />
        );
      }
    },
    {
      minWidth: 120,
      render: (text: string, record: Datasource) => {
        const type = TYPES[record?.connector?.id];
        if (!type) return data.connectors[record.connector.id]?.name || record.connector.id;
        return type.name;
      },
      title: t('page.datasource.columns.type')
    },
    // {
    //   dataIndex: ['sync', 'enabled'],
    //   title: t('page.datasource.labels.permission_sync'),
    //   render: (value: number) => {
    //     return value ? t('page.datasource.labels.isEnabled') : '-'
    //   },
    // },
    // {
    //   dataIndex: 'strategy',
    //   title: t('page.datasource.columns.sync_policy'),
    // },
    {
      key: 'sync_run',
      minWidth: 170,
      align: 'center',
      title: t('page.datasource.columns.latest_sync_time'),
      render: (_: unknown, record: Datasource) => {
        const run = syncStatus[record.id]?.run;
        if (!run) {
          return (
            <Tooltip title={t('page.searchOps.syncNever')}>
              <MinusCircleOutlined style={{ color: 'var(--ant-color-text-quaternary)' }} />
            </Tooltip>
          );
        }
        return (
          <Tooltip title={syncRunDetail(run)} overlayStyle={{ maxWidth: 420 }}>
            <span className="inline-flex cursor-pointer items-center">{syncRunIcon(run)}</span>
          </Tooltip>
        );
      }
    },
    {
      dataIndex: 'updated',
      minWidth: 150,
      title: t('page.datasource.labels.updated'),
      render: (value: number) => <DateTime value={value} />
    },
    // {
    //   dataIndex: 'sync_status',
    //   title: t('page.datasource.columns.sync_status'),
    // },
    {
      dataIndex: ['sync', 'enabled'],
      render: (value: boolean, record: Datasource) => {
        return (
          <Switch
            checked={value}
            disabled={!permissions.update || !hasEdit(record)}
            size='small'
            onChange={v => onSyncEnabledChange(v, record)}
          />
        );
      },
      align: 'center',
      title: t('page.datasource.new.labels.sync_enabled'),
      width: 100
    },
    {
      dataIndex: 'enabled',
      render: (value: boolean, record: Datasource) => {
        return (
          <Switch
            disabled={!permissions.update || !hasEdit(record)}
            size='small'
            value={value}
            onChange={v => onEnabledChange(v, record)}
          />
        );
      },
      align: 'center',
      title: t('page.datasource.new.labels.enabled'),
      width: 100
    },
    {
      fixed: 'right',
      hidden: !permissions.update && !permissions.delete,
      render: (_, record) => {
        const items: MenuProps['items'] = [];
        if (permissions.read && permissions.update && hasEdit(record)) {
          items.push({
            key: '2',
            label: t('common.edit')
          });
          // 立即同步：仅数据源已启用且同步已启用时可用（后端同样校验）
          items.push({
            key: '3',
            disabled: !(record.enabled && record.sync?.enabled) || syncingId === record.id,
            label: t('page.datasource.new.labels.immediate_sync')
          });
        }
        if (permissions.delete && isEditorOwner(record)) {
          items.push({
            key: '1',
            label: t('common.delete')
          });
        }
        if (items.length === 0) return null;
        return (
          <Dropdown menu={{ items, onClick: ({ key }) => onMenuClick({ key, record }) }}>
            <EllipsisOutlined className='cursor-pointer'/>
          </Dropdown>
        );
      },
      title: t('common.operation'),
      width: 60
    }
  ].filter(item => Boolean(item));

  const initialData = {
    connectors: {},
    data: [],
    total: 0
  };
  const [data, setData] = useState(initialData);
  const [loading, setLoading] = useState(false);
  const [syncingId, setSyncingId] = useState<string | undefined>(undefined);
  const [syncStatus, setSyncStatus] = useState<Record<string, SyncStatusItem>>({});

  const [keyword, setKeyword] = useState();

  const loadSyncStatus = async () => {
    try {
      const res = await fetchSyncStatus();
      const map: Record<string, SyncStatusItem> = {};
      for (const it of res?.data?.items ?? []) {
        if (it?.id) map[it.id] = it;
      }
      setSyncStatus(map);
    } catch {
      // 非致命：同步列降级为「从未运行」
    }
  };

  const fetchData = async () => {
    setLoading(true);
    loadSyncStatus();
    const res = await fetchDataSourceList(queryParams);
    if (res?.data) {
      const newData = formatESSearchResult(res?.data);
      if (newData.data.length > 0) {
        const resources = newData.data.map(item => ({
          resource_id: item.id,
          resource_type: resourceType,
          resource_category_type: resourceCategoryType,
          resource_category_id: item.connector?.id
        }));
        const dataWithShares = await addSharesToData(newData.data, resources);
        if (dataWithShares) {
          newData.data = dataWithShares;
        }
        const connectorRes = await getConnectorByIDs(newData.data.filter((item) => !!item.connector?.id).map(item => item.connector.id));
        if (connectorRes.data) {
          const newConnectors = formatESSearchResult(connectorRes.data);
          const connectors: any = {};
          newConnectors.data.map(item => {
            connectors[item.id] = item;
          });
          newData.connectors = connectors;
        }
      }
      setData((oldData: any) => {
        return {
          ...oldData,
          ...(newData || initialData)
        };
      });
    }
    setLoading(false);
  };

  useEffect(() => {
    fetchData();
  }, [queryParams]);

  useEffect(() => {
    setKeyword(queryParams.query);
  }, [queryParams.query]);

  const handleTableChange: TableProps<Datasource>['onChange'] = (pagination, filters, sorter) => {
    setQueryParams(params => {
      return {
        ...params,
        from: (pagination.current - 1) * pagination.pageSize,
        size: pagination.pageSize
      };
    });
  };
  const onRefreshClick = (query: string) => {
    setQueryParams(oldParams => {
      return {
        ...oldParams,
        from: query === oldParams.query ? oldParams.from : 0,
        query,
        t: new Date().valueOf()
      };
    });
  };

  const integratedStoreModalRef = useRef<IntegratedStoreModalRef>(null);

  return (
    <ListContainer>
      <ACard
        className='flex-col-stretch sm:flex-1-hidden card-wrapper'
        ref={tableWrapperRef}
        title={(
          <PageHeaderTitle
            description={t('page.datasource.subtitle')}
            icon={<DatabaseOutlined />}
            title={t('page.datasource.title')}
          />
        )}
      >
        <div className='mb-4 flex flex-wrap items-center justify-between gap-12px'>
          <Search
            addonBefore={<FilterOutlined />}
            className='w-full max-w-360px sm:!w-300px'
            enterButton={t('common.refresh')}
            value={keyword}
            onChange={e => setKeyword(e.target.value)}
            onSearch={onRefreshClick}
          />
          {permissions.create && (
            <Button
              icon={<PlusOutlined />}
              type='primary'
              onClick={() =>  nav(`/data-source/new-first`)}
            >
              {t('common.add')}
            </Button>
          )}
        </div>
        <Table<Datasource>
          columns={columns}
          dataSource={data.data}
          loading={loading}
          rowKey='id'
          scroll={{ ...scrollConfig, x: 'max-content' }}
          size='middle'
          pagination={{
            current: Math.floor(queryParams.from / queryParams.size) + 1,
            total: data.total?.value || data?.total,
            showSizeChanger: true,
            showTotal: total => t('common.totalItems', { total: String(total) })
          }}
          onChange={handleTableChange}
        />
      </ACard>

      <IntegratedStoreModal ref={integratedStoreModalRef} />
    </ListContainer>
  );
}
