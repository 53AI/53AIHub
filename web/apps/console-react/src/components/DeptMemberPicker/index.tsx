import {
  CheckOutlined,
  CloseOutlined,
} from "@ant-design/icons";
import { Button, Modal, Radio, Tree, Skeleton, Tooltip } from "antd";
import { SvgIcon, Search } from "@km/shared-components-react";
import type { TreeProps } from "antd";
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  forwardRef,
  useImperativeHandle,
  useCallback,
} from "react";
import { t } from "@/locales";
import { groupApi } from "@/api/modules/group";
import { GROUP_TYPE, type GroupType } from "@/constants/group";
import type { ScopeItem } from "@km/shared-business/agent-create";
import { loadScopeDictionary } from "@/hooks/useScopeDictionary";

export interface DeptMemberPickerValue {
  value: number | string;
  label: string;
  name?: string;
  uid?: string;
  user_id?: number;
  did?: number;
  type?: "member" | "group" | "department" | "company";
  dept_id_list?: number[];
  group_id?: number;
  group_name?: string;
  nickname?: string;
  scope_type?: "company" | "department" | "user" | "group";
}

export interface DeptMemberPickerRef {
  open: () => void;
  close: () => void;
}

export interface DeptMemberPickerProps {
  /** simpleValue=true 时为 number[]，否则为 DeptMemberPickerValue[] */
  value?: DeptMemberPickerValue[] | number[];
  /** simpleValue=true 时参数为 number[]，否则为 DeptMemberPickerValue[] */
  onChange?: (value: DeptMemberPickerValue[] | number[]) => void;
  onConfirm?: (result: { value: DeptMemberPickerValue[] | number[] }) => void;
  onValueChange?: (result: {
    value: DeptMemberPickerValue[] | number[];
  }) => void;
  type?: "general" | "department" | "user" | "group" | "scope";
  defaultFirstValue?: boolean;
  defaultAll?: boolean;
  defaultFirst?: boolean;
  multiple?: boolean;
  showGroup?: boolean;
  allowSelectAllCompany?: boolean;
  trigger?: React.ReactNode;
  children?: React.ReactNode;
  groupType?: GroupType;
  simpleValue?: boolean;
}

interface TreeNode {
  value: number | string;
  label: string;
  name?: string;
  uid?: string;
  user_id?: number;
  did?: number;
  type?: "member" | "group" | "department";
  children?: TreeNode[];
  dept_id_list?: number[];
  group_id?: number;
  group_name?: string;
}

/**
 * 把成员挂到部门树对应节点下。
 *
 * 兜底：成员的 dept_id_list 若与树中任何部门都不匹配（例如成员部门来自另一个
 * 同步来源、部门被删除、或被权限过滤），原 findData 会把它静默丢弃，导致该
 * 成员在选择器里完全消失。这里把这些“孤儿成员”回退挂到根节点(did=0)，保证
 * 列表数据里的每个成员都能被看到、被选中。
 *
 * 既有行为保持不变：dept_id_list 为空的成员挂根节点；命中多个部门的成员挂到
 * 所有匹配节点。
 */
function buildTreeWithUsers(deptTree: TreeNode[], users: TreeNode[]): TreeNode[] {
  const deptDidSet = new Set<number>();
  const collectDid = (nodes: TreeNode[]) => {
    nodes.forEach((node) => {
      if (typeof node.did === "number") deptDidSet.add(node.did);
      if (node.children) collectDid(node.children);
    });
  };
  collectDid(deptTree);

  const attach = (node: TreeNode): TreeNode => {
    const children = (node.children || []).map((child) => attach(child));
    users.forEach((user) => {
      const deptIdList = user.dept_id_list || [];
      // 成员的所有部门都不在这棵树上 → 视为孤儿，挂到根节点
      const isOrphan =
        deptIdList.length > 0 &&
        !deptIdList.some((did) => deptDidSet.has(did));
      const shouldAttach =
        deptIdList.includes(node.did as number) ||
        (!deptIdList.length && node.did === 0) ||
        (isOrphan && node.did === 0);
      if (shouldAttach) {
        children.push(JSON.parse(JSON.stringify(user)));
      }
    });
    return { ...node, children };
  };

  return deptTree.map((node) => attach(node));
}

function DeptMemberPickerInner(
  props: DeptMemberPickerProps,
  ref: React.ForwardedRef<DeptMemberPickerRef>,
) {
  const {
    value = [],
    onChange,
    onConfirm,
    onValueChange,
    type = "general",
    defaultFirstValue = true,
    defaultAll = false,
    defaultFirst = false,
    multiple = true,
    showGroup = false,
    allowSelectAllCompany = false,
    trigger,
    children,
    groupType = GROUP_TYPE.INTERNAL_USER,
    simpleValue = false,
  } = props;

  const isGroupMode = type === "group";
  const isScopeMode = type === "scope";
  const triggerElement = trigger || children;

  const [visible, setVisible] = useState(false);
  const [treeData, setTreeData] = useState<TreeNode[]>([]);
  const [groupData, setGroupData] = useState<TreeNode[]>([]);
  const [selectedValue, setSelectedValue] = useState<DeptMemberPickerValue[]>(
    [],
  );
  const [selectionMode, setSelectionMode] = useState<"member" | "group">(
    isGroupMode ? "group" : "member",
  );
  const [keyword, setKeyword] = useState("");
  const [loading, setLoading] = useState(false);
  const [, setRootData] = useState<TreeNode>({} as TreeNode);
  const [visibleCount, setVisibleCount] = useState<number | null>(null); // null 表示未检测，显示全部
  const ulRef = useRef<HTMLUListElement>(null);

  const treeRef = useRef<any>(null);
  const treeGroupRef = useRef<any>(null);
  const didApplyDefault = useRef(false);

  const onChangeRef = useRef(onChange);
  const onConfirmRef = useRef(onConfirm);
  const onValueChangeRef = useRef(onValueChange);
  const defaultFirstValueRef = useRef(defaultFirstValue);
  const valueRef = useRef(value);

  // 跟踪所有延迟应用默认值的 setTimeout ID
  // 修复 race condition: 编辑模式 store 残留 is_new=true 时, 首次渲染调度 setTimeout,
  // 父组件 reset() 后 defaultFirstValue 翻转为 false, 但 setTimeout 仍待触发
  const pendingTimersRef = useRef<Set<ReturnType<typeof setTimeout>>>(new Set());

  // 调度延迟调用并自动注册, 便于 unmount / deps 变化时统一清理
  const scheduleDefault = (cb: () => void) => {
    const id = setTimeout(() => {
      pendingTimersRef.current.delete(id);
      cb();
    }, 0);
    pendingTimersRef.current.add(id);
  };

  useEffect(() => {
    onChangeRef.current = onChange;
    onConfirmRef.current = onConfirm;
    onValueChangeRef.current = onValueChange;
  }, [onChange, onConfirm, onValueChange]);

  useEffect(() => {
    defaultFirstValueRef.current = defaultFirstValue;
  }, [defaultFirstValue]);

  useEffect(() => {
    valueRef.current = value;
  }, [value]);

  // unmount 时清理所有 in-flight timers
  useEffect(() => {
    return () => {
      pendingTimersRef.current.forEach((id) => {
        clearTimeout(id);
      });
      pendingTimersRef.current.clear();
    };
  }, []);

  // 当 defaultFirstValue 从 false 变为 true 时，重置 didApplyDefault
  const prevDefaultFirstValueRef = useRef(defaultFirstValue);
  useEffect(() => {
    if (defaultFirstValue && !prevDefaultFirstValueRef.current) {
      didApplyDefault.current = false;
    }
    prevDefaultFirstValueRef.current = defaultFirstValue;
  }, [defaultFirstValue]);

  // 辅助函数：在树中查找节点
  const findNodeInTree = useCallback((nodes: TreeNode[], targetId: number | string): TreeNode | null => {
    for (const node of nodes) {
      if (node.value === targetId || node.did === targetId || node.user_id === targetId) {
        return node;
      }
      if (node.children) {
        const found = findNodeInTree(node.children, targetId);
        if (found) return found;
      }
    }
    return null;
  }, []);

  // Normalize value for display (handles simpleValue number[] → display items)
  const displayItems = useMemo(() => {
    if (isScopeMode && simpleValue && Array.isArray(value) && value.length > 0) {
      // value 是 ScopeItem[]，需要转换为显示格式
      return (value as ScopeItem[]).map((item) => {
        if (item.scope_type === 'company') {
          return { value: 0, label: t('internal_user.status.all'), type: 'company', scope_type: 'company' };
        }
        // 从树数据或分组数据中查找真实名称
        const node = findNodeInTree(treeData, item.target_id);
        const group = groupData.find(g => g.value === item.target_id);
        return {
          value: item.target_id,
          label: node?.label || node?.name || group?.label || group?.group_name || String(item.target_id),
          type: item.scope_type === 'group' ? 'group' :
                item.scope_type === 'user' ? 'member' : 'department',
          scope_type: item.scope_type,
        };
      });
    }
    if (
      isGroupMode &&
      simpleValue &&
      Array.isArray(value) &&
      value.length > 0 &&
      typeof value[0] === "number"
    ) {
      // 过滤掉不在 groupData 中的值
      return (value as number[])
        .filter((id) => groupData.some((g) => g.value === id))
        .map((id) => {
          const group = groupData.find((g) => g.value === id);
          return {
            value: id,
            label: group?.label || group?.group_name || String(id),
            name: group?.label || group?.group_name || group?.name || "",
            type: "group" as const,
            group_id: id as any,
            group_name: group?.group_name || group?.label || "",
          };
        });
    }
    // 标准化数据格式，确保 name 字段存在
    return (value as DeptMemberPickerValue[]).map((item: any) => ({
      ...item,
      name: item.name || item.label || "",
      label: item.label || item.name || "",
      value: item.value ?? item.did ?? item.user_id ?? 0,
    }));
  }, [isScopeMode, isGroupMode, simpleValue, value, groupData, treeData, findNodeInTree]);

  // 检测是否换行，动态调整显示数量
  useEffect(() => {
    const ul = ulRef.current;
    if (!ul || displayItems.length <= 3) {
      setVisibleCount(null);
      return;
    }

    const checkOverflow = () => {
      if (!ul) return;

      const lis = ul.querySelectorAll('li[data-item="true"]');
      if (lis.length < 2) {
        setVisibleCount(3);
        return;
      }

      const firstTop = lis[0].offsetTop;
      for (let i = 1; i < lis.length; i++) {
        if (lis[i].offsetTop > firstTop + 2) {
          // 换行了，保留到换行前一个，再减 1 给 +n 和 button 留空间
          setVisibleCount(Math.max(1, i - 2));
          return;
        }
      }
      // 没换行，最多显示 3 个
      setVisibleCount(3);
    };

    // 监听容器尺寸变化
    const resizeObserver = new ResizeObserver(() => {
      requestAnimationFrame(checkOverflow);
    });
    resizeObserver.observe(ul);

    return () => {
      resizeObserver.disconnect();
    };
  }, [displayItems]);

  // setModelValue - 与 Vue 的 setModelValue 一致
  const setModelValue = (params: { value?: DeptMemberPickerValue[] } = {}) => {
    const newValue = JSON.parse(JSON.stringify(params.value || []));
    setSelectedValue(newValue);
    onChange?.(newValue);
    onValueChange?.({ value: newValue });
  };

  // 获取部门树 / 用户 / 分组 - 走共享字典加载器,与列表层 / ScopeDisplay 命中同一 cache key
  const fetchDictionary = async () => {
    const dict = await loadScopeDictionary();
    return {
      deptTree: dict.treeData,
      users: dict.users.map((item: any) => ({
        ...item,
        value: +item.user_id || 0,
        label: item.nickname || item.name || "",
        type: "member" as const,
      })),
      groups: dict.groups.map((item: any) => ({
        ...item,
        value: item.group_id || 0,
        label: item.group_name || "",
        type: "group" as const,
      })),
    };
  };

  // 获取分组数据(仅 group 模式且 groupType 非默认内部用户时需要单独加载)
  const fetchGroupData = async (gType?: GroupType) => {
    const list = await groupApi.list({
      params: { group_type: gType || groupType },
    });
    const data = list.map((item: any) => ({
      ...item,
      value: item.group_id || 0,
      label: item.group_name || "",
      type: "group" as const,
    }));
    setGroupData(data);
    return data;
  };

  // 初始化
  useEffect(() => {
    const init = async () => {
      if (isScopeMode) {
        setLoading(true);
        try {
          const dict = await fetchDictionary();

          // 构建包含用户的树（孤儿成员回退挂到根节点，见 buildTreeWithUsers）
          const treeWithUsers = buildTreeWithUsers(dict.deptTree, dict.users);
          setTreeData(treeWithUsers);
          setGroupData(dict.groups);
          setRootData(dict.deptTree[0] || {});

          // 默认选中全公司（初始化时应用）
          const isEmpty = !valueRef.current || (Array.isArray(valueRef.current) && valueRef.current.length === 0);
          if (!didApplyDefault.current && isEmpty && defaultFirstValueRef.current) {
            didApplyDefault.current = true;
            const companyNode = {
              value: 0,
              label: t('internal_user.status.all'),
              type: 'company' as const,
              scope_type: 'company' as const,
            };
            scheduleDefault(() => {
              // re-check: 调度后 defaultFirstValue 可能已翻转为 false (例如父组件 reset)
              // 或 value 已被外部填入, 此时不应再覆盖
              if (!defaultFirstValueRef.current) return;
              const currentValue = valueRef.current;
              const stillEmpty = !currentValue || (Array.isArray(currentValue) && currentValue.length === 0);
              if (!stillEmpty) return;
              if (simpleValue) {
                onChangeRef.current?.([{ scope_type: 'company', target_id: 0 }]);
              } else {
                onChangeRef.current?.([companyNode]);
              }
            });
          }
        } finally {
          setLoading(false);
        }
        return;
      }

      if (isGroupMode) {
        setLoading(true);
        try {
          const groups = await fetchGroupData();
          const isEmpty =
            !value || (Array.isArray(value) && value.length === 0);
          if (!didApplyDefault.current && isEmpty) {
            didApplyDefault.current = true;
            if (defaultAll) {
              const allIds = groups.map((g) => g.value);
              scheduleDefault(() => {
                // re-check: value 可能已被外部填入
                const currentValue = valueRef.current;
                const stillEmpty = !currentValue || (Array.isArray(currentValue) && currentValue.length === 0);
                if (!stillEmpty) return;
                if (simpleValue) {
                  onChangeRef.current?.(allIds as number[]);
                } else {
                  onChangeRef.current?.(groups as DeptMemberPickerValue[]);
                }
              });
            } else if (defaultFirst && groups.length > 0) {
              const firstGroup = groups[0];
              scheduleDefault(() => {
                const currentValue = valueRef.current;
                const stillEmpty = !currentValue || (Array.isArray(currentValue) && currentValue.length === 0);
                if (!stillEmpty) return;
                if (simpleValue) {
                  onChangeRef.current?.([firstGroup.value] as number[]);
                } else {
                  onChangeRef.current?.([firstGroup] as DeptMemberPickerValue[]);
                }
              });
            }
          }
        } finally {
          setLoading(false);
        }
        return;
      }

      if (["general", "department", "user"].includes(type)) {
        const dict = await fetchDictionary();
        const root = dict.deptTree[0] || {};
        setRootData(root);

        // 用 valueRef.current 而非闭包 value: 编辑场景下组件挂载时 value=[],
        // 父组件 (如 UserInternalEditDrawer) 随后 setFieldsValue 写入真实部门,
        // 字典异步加载完成后闭包 value 仍是旧的 [], 会把真实部门覆盖为根节点
        if (defaultFirstValue && !(valueRef.current || []).length) {
          setModelValue({ value: [root] });
        }

        const users = ["general", "user"].includes(type) ? dict.users : [];

        if (["general", "user"].includes(type) && users.length) {
          setTreeData(buildTreeWithUsers(dict.deptTree, users));
        } else {
          // department 模式(或 general/user 无成员数据时)直接使用部门树
          // 修复: 此前缺少该分支, type="department" 时 treeData 永远为 [],
          // 导致编辑抽屉点"修改"打开弹窗后部门树不显示
          setTreeData(dict.deptTree);
        }
      }

      if (showGroup) {
        await fetchGroupData();
      }
    };

    init();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // 当 defaultFirstValue 变化且数据加载完成时，应用默认值（用于新建模式）
  useEffect(() => {
    if (!isScopeMode) return;
    if (!defaultFirstValue) return;
    if (treeData.length === 0) return; // 数据还没加载完成

    const isEmpty = !valueRef.current || (Array.isArray(valueRef.current) && valueRef.current.length === 0);
    if (!didApplyDefault.current && isEmpty) {
      didApplyDefault.current = true;
      const companyNode = {
        value: 0,
        label: t('internal_user.status.all'),
        type: 'company' as const,
        scope_type: 'company' as const,
      };
      scheduleDefault(() => {
        // re-check: deps 变化时 (如 defaultFirstValue: true → false) 清理 in-flight timer
        // 但同 effect 实例 cleanup 不会触发, 需回调内再检
        if (!defaultFirstValue) return;
        const currentValue = valueRef.current;
        const stillEmpty = !currentValue || (Array.isArray(currentValue) && currentValue.length === 0);
        if (!stillEmpty) return;
        if (simpleValue) {
          onChangeRef.current?.([{ scope_type: 'company', target_id: 0 }]);
        } else {
          onChangeRef.current?.([companyNode]);
        }
      });
    }
    return () => {
      // deps 变化时清理 in-flight timer
      pendingTimersRef.current.forEach((id) => {
        clearTimeout(id);
      });
      pendingTimersRef.current.clear();
    };
  }, [isScopeMode, defaultFirstValue, treeData.length, simpleValue]);

  // 打开对话框
  const open = () => {
    let normalizedValue: DeptMemberPickerValue[];

    // scope 模式：将 ScopeItem[] 转换为 DeptMemberPickerValue[]
    if (isScopeMode && simpleValue && Array.isArray(value) && value.length > 0) {
      normalizedValue = (value as ScopeItem[]).map((item) => {
        if (item.scope_type === 'company') {
          return {
            value: 0,
            label: t('internal_user.status.all'),
            type: 'company' as const,
            scope_type: 'company' as const,
          };
        }
        // 从树数据或分组数据中查找真实名称
        const node = findNodeInTree(treeData, item.target_id);
        const group = groupData.find(g => g.value === item.target_id);

        if (item.scope_type === 'group') {
          return {
            value: item.target_id,
            label: group?.label || group?.group_name || String(item.target_id),
            type: 'group' as const,
            scope_type: 'group' as const,
            group_id: item.target_id,
          };
        } else if (item.scope_type === 'user') {
          return {
            value: item.target_id,
            label: node?.label || node?.name || String(item.target_id),
            type: 'member' as const,
            scope_type: 'user' as const,
            user_id: item.target_id,
          };
        } else {
          // department
          return {
            value: item.target_id,
            label: node?.label || node?.name || String(item.target_id),
            type: 'department' as const,
            scope_type: 'department' as const,
            did: item.target_id,
          };
        }
      });
    } else if (
      isGroupMode &&
      simpleValue &&
      Array.isArray(value) &&
      value.length > 0 &&
      typeof value[0] === "number"
    ) {
      // 过滤掉不在 groupData 中的值，只展示匹配到的内部用户分组
      normalizedValue = (value as number[])
        .filter((id) => groupData.some((g) => g.value === id))
        .map((id) => {
          const group = groupData.find((g) => g.value === id);
          return group ? { ...group } : { value: id, label: String(id), type: "group" as const };
        });
    } else {
      normalizedValue = JSON.parse(JSON.stringify(value)).map(
        (item: any = {}) => {
          item.value = +item.value || +item.did || +item.user_id || 0;
          item.label = item.label || item.name || "";
          return item;
        },
      );
    }
    setSelectedValue(normalizedValue);
    setKeyword("");
    setVisible(true);
  };

  const close = () => {
    setVisible(false);
  };

  useImperativeHandle(ref, () => ({
    open,
    close,
  }));

  // 过滤节点 - 与 Vue 的 filterNode 一致
  const filterNode = (nodeValue: string, data: any): boolean => {
    if (!nodeValue) return true;
    if (selectionMode === "group") {
      return (
        (data.label || "").includes(nodeValue) ||
        (data.group_name || "").includes(nodeValue)
      );
    }
    return (
      (data.name || "").includes(nodeValue) ||
      (data.label || "").includes(nodeValue)
    );
  };

  // 过滤树数据 - 递归过滤并保留匹配节点的父节点
  const filterTreeData = useCallback(
    (data: TreeNode[], keyword: string): TreeNode[] => {
      if (!keyword.trim()) return data;

      const filterNodeRecursive = (nodes: TreeNode[]): TreeNode[] => {
        return nodes
          .map((node) => {
            const filteredChildren = node.children
              ? filterNodeRecursive(node.children)
              : [];

            const isMatch = filterNode(keyword, node);

            // 如果当前节点匹配或有匹配的子节点，保留该节点
            if (isMatch || filteredChildren.length > 0) {
              return {
                ...node,
                children: filteredChildren,
              };
            }
            return null;
          })
          .filter((node) => node !== null) as TreeNode[];
      };

      return filterNodeRecursive(data);
    },
    [selectionMode],
  );

  // 过滤后的树数据
  const filteredTreeData = useMemo(() => {
    return filterTreeData(treeData, keyword);
  }, [treeData, keyword, filterTreeData]);

  // 过滤后的分组数据
  const filteredGroupData = useMemo(() => {
    if (!keyword.trim()) return groupData;
    return groupData.filter((node) => filterNode(keyword, node));
  }, [groupData, keyword]);

  // 处理节点点击 - 与 Vue 的 handleNodeClick 一致
  const handleNodeClick = (data: TreeNode) => {
    if (isScopeMode) {
      const scopeType = data.did === 0 ? 'company' :
                        data.user_id ? 'user' : 'department';
      const nodeValue = {
        value: data.value,
        label: data.label || data.name || '',
        type: data.user_id ? 'member' : (data.did === 0 ? 'company' : 'department'),
        scope_type: scopeType,
        user_id: data.user_id,
        did: data.did,
      };
      // 多选切换逻辑
      if (multiple) {
        if (selectedValue.some((i) => i.value === data.value)) {
          setSelectedValue(selectedValue.filter((i) => i.value !== data.value));
        } else {
          setSelectedValue([...selectedValue, nodeValue]);
        }
      } else {
        setSelectedValue([nodeValue]);
      }
      return;
    }

    if (type === "user") {
      if (allowSelectAllCompany) {
        if (!data.user_id && data.value) return;
      } else if (!data.user_id) {
        return;
      }
    }

    if (multiple) {
      if (selectedValue.some((i) => i.value === data.value)) {
        setSelectedValue(selectedValue.filter((i) => i.value !== data.value));
      } else {
        setSelectedValue([...selectedValue, data]);
      }
    } else {
      setSelectedValue([data]);
    }
  };

  // 处理分组节点点击 - 与 Vue 的 handleNodeClickGroup 一致
  const handleNodeClickGroup = (data: TreeNode) => {
    // 为 scope 模式添加必要的类型标识
    const nodeValue = isScopeMode ? {
      ...data,
      type: 'group' as const,
      scope_type: 'group' as const,
    } : data;

    if (selectedValue.some((i) => i.value === data.value)) {
      setSelectedValue(selectedValue.filter((i) => i.value !== data.value));
    } else {
      setSelectedValue([...selectedValue, nodeValue]);
    }
  };

  // 移除选中项
  const handleRemove = (item: DeptMemberPickerValue) => {
    setSelectedValue(selectedValue.filter((i) => i.value !== item.value));
  };

  // 确认
  const handleConfirm = () => {
    if (isScopeMode) {
      const scopes = selectedValue.map((item) => ({
        scope_type: item.scope_type || (
          item.did === 0 ? 'company' :
          item.user_id ? 'user' :
          'department'
        ),
        target_id: item.value as number,
      }));
      onChangeRef.current?.(scopes);
      onConfirmRef.current?.({ value: scopes });
      onValueChangeRef.current?.({ value: scopes });
      close();
      return;
    }

    if (simpleValue) {
      const ids = selectedValue.map((item) => item.value);
      onChangeRef.current?.(ids as number[]);
      onConfirmRef.current?.({ value: ids as number[] });
      onValueChangeRef.current?.({ value: ids as number[] });
    } else {
      setModelValue({ value: selectedValue });
      onConfirmRef.current?.({ value: selectedValue });
    }
    close();
  };

  // 渲染树节点 - 与 Vue 的 template #default="{ data }" 一致
  const renderTreeData = (data: TreeNode[]): TreeProps["treeData"] => {
    return data.map((node) => ({
      key: node.value,
      ...node,
      children: node.children ? renderTreeData(node.children) : undefined,
    }));
  };

  // 渲染树节点标题 - 使用 titleRender 让节点占满整行
  const renderTreeTitle = (nodeData: any) => {
    const node = nodeData as TreeNode;
    return (
      <div
        className="w-full flex items-center gap-2 group"
        onClick={() => handleNodeClick(node)}
      >
        <SvgIcon
          name={node.user_id ? "member" : "department"}
          width="16px"
          height="16px"
          color={
            selectedValue.some((i) => i.value === node.value)
              ? "#3664EF"
              : "#999"
          }
        />
        <div
          className={`flex-1 w-0 text-sm truncate ${
            selectedValue.some((i) => i.value === node.value)
              ? "text-brand"
              : "text-primary"
          }`}
          title={node.label}
        >
          {node.label}
        </div>
        {selectedValue.some((i) => i.value === node.value) && (
          <CheckOutlined style={{ color: "#3664EF" }} />
        )}
      </div>
    );
  };

  // 渲染分组树节点数据
  const renderGroupTreeData = (data: TreeNode[]): TreeProps["treeData"] => {
    return data.map((node) => ({
      key: node.value,
      ...node,
    }));
  };

  // 渲染分组树节点标题
  const renderGroupTreeTitle = (nodeData: any) => {
    const node = nodeData as TreeNode;
    return (
      <div
        className="w-full flex items-center gap-2 group"
        onClick={() => handleNodeClickGroup(node)}
      >
        <SvgIcon
          name="user-group"
          width="16px"
          height="16px"
          color={
            selectedValue.some((i) => i.value === node.value)
              ? "#3664EF"
              : "#999"
          }
        />
        <div
          className={`flex-1 w-0 text-sm truncate ${
            selectedValue.some((i) => i.value === node.value)
              ? "text-brand"
              : "text-primary"
          }`}
          title={node.label}
        >
          {node.label}
        </div>
        {selectedValue.some((i) => i.value === node.value) && (
          <CheckOutlined style={{ color: "#3664EF" }} />
        )}
      </div>
    );
  };

  return (
    <Skeleton className="w-full" active loading={(isGroupMode || isScopeMode) && loading}>
      <div className="relative">
        {/* 隐藏的测量容器，用于检测换行 */}
        {displayItems.length > 3 && !triggerElement && (
          <ul
            ref={ulRef}
            className="w-full flex items-center flex-wrap gap-2 absolute left-0 top-0 opacity-0 pointer-events-none"
            style={{ visibility: 'hidden' }}
          >
            {displayItems.map((item, index) => (
              <li
                data-item="true"
                key={item.value ?? item.did ?? index}
                className="h-8 flex items-center gap-2 px-2 border border-[#E5E5E5] rounded text-tertiary"
              >
                {item.label || item.group_name || item.name}
              </li>
            ))}
            {/* 模拟 +n */}
            <li className="h-8 flex items-center px-2 text-tertiary">+n</li>
            {/* 模拟 button */}
            <li className="h-8 px-4 flex items-center">修改</li>
          </ul>
        )}

        {triggerElement ? (
          <div onClick={open}>{triggerElement}</div>
        ) : isScopeMode ? (
          <ul className="w-full flex items-center flex-wrap gap-2">
            {displayItems.slice(0, visibleCount ?? 3).map((item, index) => (
              <li
                key={item.value ?? index}
                className="h-8 flex items-center gap-2 px-2 box-border border border-[#E5E5E5] rounded text-tertiary"
              >
                <SvgIcon
                  name={
                    item.type === 'company' ? 'department' :
                    item.type === 'group' ? 'user-group' :
                    item.type === 'member' ? 'member' : 'department'
                  }
                  width="16px"
                  height="16px"
                  color="#57A1FF"
                />
                {item.label || item.name}
              </li>
            ))}
            {displayItems.length > (visibleCount ?? 3) && (
              <Tooltip title={displayItems.slice(visibleCount ?? 3).map(i => i.label || i.name || '').join('、')}>
                <li className="h-8 flex items-center px-2 border border-[#E5E5E5] rounded text-tertiary">
                  +{displayItems.length - (visibleCount ?? 3)}
                </li>
              </Tooltip>
            )}
            <Button color="primary" variant="link" className="px-0" onClick={open}>
              {t(!displayItems.length ? "action_add" : "action_modify")}
            </Button>
          </ul>
        ) : isGroupMode ? (
          <ul className="w-full flex items-center flex-wrap gap-2">
            {displayItems.slice(0, visibleCount ?? 3).map((item, index) => (
              <li
                key={item.value ?? index}
                className="h-8 flex items-center gap-2 px-2 box-border border border-[#E5E5E5] rounded text-tertiary"
              >
                <SvgIcon
                  name="user-group"
                  width="18px"
                  height="18px"
                  color="#C7C7C7"
                />
                {item.label || item.group_name || item.name}
              </li>
            ))}
            {displayItems.length > (visibleCount ?? 3) && (
              <Tooltip title={displayItems.slice(visibleCount ?? 3).map(i => i.label || i.group_name || i.name || '').join('、')}>
                <li className="h-8 flex items-center px-2 border border-[#E5E5E5] rounded text-tertiary">
                  +{displayItems.length - (visibleCount ?? 3)}
                </li>
              </Tooltip>
            )}
            <Button type="link" onClick={open}>
              {t(!displayItems.length ? "action_add" : "action_modify")}
            </Button>
          </ul>
        ) : (
          <ul className="w-full flex items-center flex-wrap gap-2">
            {displayItems.slice(0, visibleCount ?? 3).map((item, index) => (
              <li
                key={item.value ?? item.did ?? index}
                className="h-8 flex items-center gap-2 px-2 border border-[#E5E5E5] rounded text-tertiary"
              >
                <SvgIcon
                  name="department"
                  width="16px"
                  height="16px"
                  color="#57A1FF"
                />
                {item.name}
              </li>
            ))}
            {displayItems.length > (visibleCount ?? 3) && (
              <Tooltip title={displayItems.slice(visibleCount ?? 3).map(i => i.name || '').join('、')}>
                <li className="h-8 flex items-center px-2 border border-[#E5E5E5] rounded text-tertiary">
                  +{displayItems.length - (visibleCount ?? 3)}
                </li>
              </Tooltip>
            )}
            <Button color="primary" variant="link" onClick={open}>
              {t(!displayItems.length ? "action_add" : "action_modify")}
            </Button>
          </ul>
        )}

        <Modal
          open={visible}
          onCancel={close}
          title={t("action_select")}
          width={650}
          destroyOnHidden
          mask={{ closable: false }}
          getContainer={false}
          footer={
            <>
              <Button
                onClick={(e) => {
                  e.stopPropagation();
                  close();
                }}
              >
                {t("action_cancel")}
              </Button>
              <Button type="primary" onClick={handleConfirm}>
                {t("action_confirm")}
              </Button>
            </>
          }
        >
          <div className="flex h-[400px]">
            {/* 左侧选择区域 */}
            <div className="flex-1 w-0 pr-4 box-border flex flex-col border-r border-[#E5E5E5]">
              <Search
                mode="expanded"
                value={keyword}
                onDebouncedChange={setKeyword}
                className="w-full"
                placeholder={
                  isScopeMode
                    ? t("internal_user.scope.search_placeholder")
                    : isGroupMode
                      ? t("internal_user.group.search_placeholder_v2")
                      : type === "user"
                        ? t("internal_user.organization.user_search_placeholder")
                        : t(
                            "internal_user.organization.department_search_placeholder",
                          )
                }
              />

              {isScopeMode ? (
                <>
                  <Radio.Group
                    value={selectionMode}
                    onChange={(e) => setSelectionMode(e.target.value)}
                    className="mt-4"
                  >
                    <Radio.Button value="member">
                      {t("common.member")}
                    </Radio.Button>
                    <Radio.Button value="group">{t("group")}</Radio.Button>
                  </Radio.Group>

                  {selectionMode === "member" && (
                    <Tree
                      ref={treeRef}
                      className="mt-4 flex-1 h-0 box-border pr-1 overflow-auto"
                      treeData={renderTreeData(filteredTreeData)}
                      defaultExpandedKeys={[0]}
                      selectable={false}
                      titleRender={renderTreeTitle}
                      blockNode
                    />
                  )}
                  {selectionMode === "group" && (
                    <Tree
                      ref={treeGroupRef}
                      className="mt-4 flex-1 h-0 box-border pr-1 overflow-auto"
                      treeData={renderGroupTreeData(filteredGroupData)}
                      defaultExpandedKeys={[0]}
                      selectable={false}
                      titleRender={renderGroupTreeTitle}
                      blockNode
                    />
                  )}
                </>
              ) : isGroupMode ? (
                <Tree
                  ref={treeGroupRef}
                  className="mt-4 flex-1 h-0 box-border pr-1 overflow-auto"
                  treeData={renderGroupTreeData(filteredGroupData)}
                  defaultExpandedKeys={[0]}
                  selectable={false}
                  titleRender={renderGroupTreeTitle}
                  blockNode
                />
              ) : (
                <>
                  {showGroup && (
                    <Radio.Group
                      value={selectionMode}
                      onChange={(e) => setSelectionMode(e.target.value)}
                      className="mt-4"
                    >
                      <Radio.Button value="member">
                        {t("common.member")}
                      </Radio.Button>
                      <Radio.Button value="group">{t("group")}</Radio.Button>
                    </Radio.Group>
                  )}

                  {selectionMode === "member" && (
                    <Tree
                      ref={treeRef}
                      className="mt-4 flex-1 h-0 box-border pr-1 overflow-auto"
                      treeData={renderTreeData(filteredTreeData)}
                      defaultExpandedKeys={[0]}
                      selectable={false}
                      titleRender={renderTreeTitle}
                      blockNode
                    />
                  )}
                  {selectionMode === "group" && (
                    <Tree
                      ref={treeGroupRef}
                      className="mt-4 flex-1 h-0 box-border pr-1 overflow-auto"
                      treeData={renderGroupTreeData(filteredGroupData)}
                      defaultExpandedKeys={[0]}
                      selectable={false}
                      titleRender={renderGroupTreeTitle}
                      blockNode
                    />
                  )}
                </>
              )}
            </div>

            {/* 右侧已选区域 */}
            <div className="flex-1 w-0 pl-4 box-border flex flex-col">
              <div className="h-10 flex items-center justify-between">
                <h4>{t("internal_user.scope.selected_title")}</h4>
              </div>
              <div className="flex-1 h-0 w-full mt-3 bg-[#FBF8FB] rounded overflow-auto">
                <ul className="box-border p-4 flex items-start flex-wrap gap-2">
                  {selectedValue.map((item, index) => (
                    <li
                      key={item.value ?? item.did ?? index}
                      className="py-1 bg-white px-2 box-border border border-[#E5E5E5] rounded-sm flex items-center gap-1"
                    >
                      {item.type === "company" && (
                        <SvgIcon
                          name="department"
                          width="12px"
                          height="12px"
                          color="#939499"
                        />
                      )}
                      {item.type === "member" && (
                        <SvgIcon
                          name={item.user_id ? "member" : "department"}
                          width="12px"
                          height="12px"
                          color="#939499"
                        />
                      )}
                      {(item.type === "group" ||
                        (isGroupMode && !item.type)) && (
                        <SvgIcon
                          name="user-group"
                          width="12px"
                          height="12px"
                          color="#939499"
                        />
                      )}
                      {item.type === "department" && !item.user_id && (
                        <SvgIcon
                          name="department"
                          width="12px"
                          height="12px"
                          color="#939499"
                        />
                      )}
                      <span className="text-sm">{item.label}</span>
                      <CloseOutlined
                        className="cursor-pointer text-[#C4C4C4] hover:text-placeholder text-xs ml-1"
                        onClick={() => handleRemove(item)}
                      />
                    </li>
                  ))}
                </ul>
              </div>
            </div>
          </div>
        </Modal>
      </div>
    </Skeleton>
  );
}

export const DeptMemberPicker = forwardRef<
  DeptMemberPickerRef,
  DeptMemberPickerProps
>(DeptMemberPickerInner);

export default DeptMemberPicker;
