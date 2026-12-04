import { Checkbox, Collapse, Input, Spin, Table } from 'antd';
import type { Key } from 'react';
import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';

import { fetchPermissions } from '@/service/api/security';

import styles from './Permissions.module.less';

interface PermissionsProps {
  readonly value?: { feature?: string[] };
  readonly onChange?: (value: { feature?: string[] }) => void;
  readonly filters?: { feature?: string[] };
}

type FeatureItem = {
  id: string;
  category: string;
  resource: string;
  action: string;
};

// 业务域分组：后端权限按 category（coco/generic/mcp）粒度过粗，一个折叠面板塞几十个
// resource。这里按业务域重新归类，把面板拆细，便于查找与授权。数组顺序即渲染顺序。
const RESOURCE_GROUPS: Array<{ key: string; resources: string[] }> = [
  {
    key: 'content',
    resources: ['document', 'attachment', 'datasource', 'connector', 'integration']
  },
  {
    key: 'ai',
    resources: ['session', 'assistant', 'cancel_session', 'model_provider', 'search']
  },
  {
    key: 'connect',
    resources: [
      'gateway_instance',
      'mcp_server',
      'endpoint',
      'skill',
      'memory',
      'rsa',
      'store:extensions',
      'clashx:proxy'
    ]
  },
  {
    key: 'wiki',
    resources: [
      'wiki_workspace',
      'wiki_kb',
      'wiki_article',
      'wiki_bookmark',
      'wiki_comment',
      'wiki_entity',
      'wiki_governance',
      'wiki_like',
      'wiki_notification',
      'entity:card',
      'entity:label'
    ]
  },
  {
    key: 'system',
    resources: ['system', 'license', 'pipeline']
  },
  {
    key: 'security',
    resources: [
      'security:role',
      'security:user',
      'security:permission',
      'security:principal',
      'security:auth:api-token',
      'security:team',
      'sharing'
    ]
  },
  {
    key: 'ops',
    resources: [
      'system:config',
      'system:queue',
      'system:stats',
      'system:task',
      'system:pipeline',
      'system:files',
      'system:elasticsearch',
      'system:debug'
    ]
  }
];

// resource -> 业务域 key 反向索引，O(1) 判定是否已归类
const RESOURCE_TO_GROUP: Record<string, string> = RESOURCE_GROUPS.reduce((acc, g) => {
  g.resources.forEach(r => {
    acc[r] = g.key;
  });
  return acc;
}, {} as Record<string, string>);

// 未归类的 resource 兜底域（后端新增 resource 而未在映射里补时，避免权限丢失）
const UNGROUPED_KEY = 'other';

export default function Permissions(props: PermissionsProps) {
  const { value = {}, onChange, filters } = props;
  const { feature: filterFeatures } = filters || {};
  const { feature = [] } = value;
  const [loading, setLoading] = useState(false);
  const [features, setFeatures] = useState<FeatureItem[]>([]);
  const [searchText, setSearchText] = useState('');
  const [onlyChecked, setOnlyChecked] = useState(false);
  const { t } = useTranslation();

  // eslint-disable-next-line @typescript-eslint/no-shadow
  const handleCheckAll = (checked: boolean, operations: any[], feature: string[]) => {
    const newFeature = [...feature];
    if (checked) {
      operations.forEach((o: { id: any }) => {
        const index = newFeature.indexOf(o.id);
        if (index === -1) {
          newFeature.push(o.id);
        }
      });
    } else {
      operations.forEach((o: { id: any }) => {
        const index = newFeature.indexOf(o.id);
        if (index !== -1) {
          newFeature.splice(index, 1);
        }
      });
    }
    if (onChange) {
      onChange({
        ...value,
        feature: newFeature
      });
    }
  };

  // eslint-disable-next-line @typescript-eslint/no-shadow
  const handleCheck = (checked: boolean, item: { id: any }, feature: string[]) => {
    const newFeature = [...feature];
    const index = newFeature.indexOf(item.id);
    if (checked) {
      if (index === -1) {
        newFeature.push(item.id);
      }
    } else if (index !== -1) {
      newFeature.splice(index, 1);
    }
    if (onChange) {
      onChange({
        ...value,
        feature: newFeature
      });
    }
  };

  const getFeatures = async () => {
    try {
      setLoading(true);

      const res: any = await fetchPermissions();
      if (Array.isArray(res.data)) {
        setFeatures(res.data);

        // eslint-disable-next-line prettier/prettier
        const filteredFeatures = feature.filter(item =>
          res.data.some((r: { id: string }) => r.id === item)
        );

        if (onChange) {
          onChange({
            ...value,
            feature: filteredFeatures
          });
        }
      } else {
        setFeatures([]);
      }
    } catch (error) {
      console.error(error);
      setFeatures([]);
    } finally {
      setLoading(false);
    }
  };

  // eslint-disable-next-line @typescript-eslint/no-shadow
  const buildTreeData = (
    features: FeatureItem[],
    filters?: string[],
    searchText?: string,
    onlyChecked?: boolean,
    checked: string[] = []
  ) => {
    const kw = (searchText || '').trim().toLowerCase();

    // 一个 operation 是否命中搜索：资源文案 / 权限文案 / 原始 key 任一包含关键词
    const matchSearch = (op: FeatureItem) => {
      if (!kw) return true;
      const resourceLabel = t(`permission.${op.resource}`).toLowerCase();
      const actionLabel = t(`permission.${op.id}`).toLowerCase();
      return (
        resourceLabel.includes(kw) ||
        actionLabel.includes(kw) ||
        op.resource.toLowerCase().includes(kw) ||
        op.id.toLowerCase().includes(kw)
      );
    };

    // 先按 filters（编辑角色时只显示当前 feature 里的 id）
    const filtered = features.filter(item => {
      if (!item.resource) return false;
      if (Array.isArray(filters) && filters.length > 0) {
        return filters.includes(item.id);
      }
      return true;
    });

    // 把一组 operation 应用「搜索 + 仅看已选」过滤
    const toRows = (ops: FeatureItem[]) => {
      let list = ops.filter(matchSearch);
      if (onlyChecked) {
        list = list.filter(o => checked.includes(o.id));
      }
      return list;
    };

    const treeData: Array<{ key: string; data: Array<{ object: string; operations: FeatureItem[] }> }> = [];

    RESOURCE_GROUPS.forEach(group => {
      const data: Array<{ object: string; operations: FeatureItem[] }> = [];
      group.resources.forEach(resource => {
        const ops = toRows(filtered.filter(f => f.resource === resource));
        if (ops.length > 0) {
          data.push({ object: resource, operations: ops });
        }
      });
      if (data.length > 0) {
        treeData.push({ key: group.key, data });
      }
    });

    // 未归类的 resource 兜底到「其他」域
    const groupedResources = new Set(Object.keys(RESOURCE_TO_GROUP));
    const ungrouped = filtered.filter(f => !groupedResources.has(f.resource));
    if (ungrouped.length > 0) {
      const byResource: Record<string, FeatureItem[]> = {};
      ungrouped.forEach(f => {
        byResource[f.resource] = byResource[f.resource] || [];
        byResource[f.resource].push(f);
      });
      const data: Array<{ object: string; operations: FeatureItem[] }> = [];
      Object.keys(byResource).forEach(resource => {
        const ops = toRows(byResource[resource]);
        if (ops.length > 0) {
          data.push({ object: resource, operations: ops });
        }
      });
      if (data.length > 0) {
        treeData.push({ key: UNGROUPED_KEY, data });
      }
    }

    return treeData;
  };

  // eslint-disable-next-line @typescript-eslint/no-shadow
  const renderCount = (item: { key?: string; data: any }, feature: string | any[]) => {
    let total = 0;
    let checked = 0;
    const operations: any[] = [];
    item.data?.forEach((d: { operations: any[]; children: any[] }) => {
      d.operations?.forEach((o: { id: any }) => {
        // eslint-disable-next-line no-plusplus
        total++;
        operations.push(o);
        if (feature.includes(o.id)) {
          // eslint-disable-next-line no-plusplus
          checked++;
        }
      });
      d.children?.forEach((c: { operations: any[] }) => {
        c.operations?.forEach((o: { id: any }) => {
          // eslint-disable-next-line no-plusplus
          total++;
          operations.push(o);
          if (feature.includes(o.id)) {
            // eslint-disable-next-line no-plusplus
            checked++;
          }
        });
      });
    });
    return (
      <>
        <span className={styles.count}>{`${checked}/${total}`}</span>
        <Checkbox
          checked={checked === total}
          indeterminate={checked > 0 && checked !== total}
          onChange={e => handleCheckAll(e.target.checked, operations, feature as string[])}
          onClick={e => {
            e.stopPropagation();
          }}
        />
      </>
    );
  };

  useEffect(() => {
    getFeatures();
  }, []);

  const treeData = useMemo(() => {
    return buildTreeData(features, filterFeatures, searchText, onlyChecked, feature);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [features, filterFeatures, searchText, onlyChecked, feature, t]);

  const items = useMemo(() => {
    return treeData.map(item => {
      const featureComponent = (
        <Table
          dataSource={item.data}
          pagination={false}
          rowKey='object'
          size='small'
          columns={[
            {
              key: 'object',
              dataIndex: 'object',
              title: t('page.role.labels.object'),
              width: 100,
              render: text => {
                // 显示 resource 的文案
                return t(`permission.${text}`);
              }
            },
            {
              key: 'operations',
              dataIndex: 'operations',
              title: t('common.operation'),
              className: styles.operations,
              render: ops => {
                // 每个 operation 是一个 { id, category, resource, action }
                return ops?.map((op: { id: Key | null | undefined }) => {
                  const label = t(`permission.${op.id}`);
                  return (
                    <Checkbox
                      checked={feature.includes(op.id as string)}
                      key={op.id}
                      onChange={e => handleCheck(e.target.checked, op, feature)}
                    >
                      {label}
                    </Checkbox>
                  );
                });
              }
            },
            {
              key: 'checkAll',
              dataIndex: 'checkAll',
              title: '',
              width: 16,
              render: (_text, record) => {
                let total = 0;
                let checked = 0;
                const operations = record.operations || [];
                operations.forEach(o => {
                  // eslint-disable-next-line no-plusplus
                  total++;
                  if (feature.includes(o.id)) {
                    // eslint-disable-next-line no-plusplus
                    checked++;
                  }
                });
                return (
                  <Checkbox
                    checked={checked === total}
                    indeterminate={checked > 0 && checked !== total}
                    onChange={e => handleCheckAll(e.target.checked, operations, feature)}
                  />
                );
              }
            }
          ]}
        />
      );
      return {
        key: item.key,
        label: <div className={styles.header}>{t(`page.role.groups.${item.key}`)}</div>,
        extra: renderCount(item, feature),
        children: featureComponent
      };
    });
  }, [treeData, feature, t]);

  // 早退放在所有 Hook 之后
  if (loading) {
    return <Spin spinning={true} />;
  }

  return (
    <div>
      <div className={styles.toolbar}>
        <Input.Search
          allowClear
          placeholder={t('page.role.searchPlaceholder')}
          value={searchText}
          onChange={e => setSearchText(e.target.value)}
          className={styles.search}
        />
        <Checkbox checked={onlyChecked} onChange={e => setOnlyChecked(e.target.checked)}>
          {t('page.role.onlyChecked')}
        </Checkbox>
      </div>
      <Collapse accordion className={styles.permissions} items={items} size='small' />
    </div>
  );
}
