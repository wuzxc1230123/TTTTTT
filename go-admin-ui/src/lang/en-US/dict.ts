/**
 * Labels for the option lists that used to live in sys_dict_data.
 *
 * The dictionary tables are gone; the two lists that surviving pages still
 * render are constants in composables/useDict.ts, and their labels are
 * translated here. Keys stay the old dict_type/dict_value identifiers so
 * translateDictLabel keeps working unchanged.
 *
 * zh-CN needs no counterpart: it renders the Chinese constants as-is.
 */
export default {
  values: {
    sys_normal_disable: {
      '2': 'Normal', // 正常
      '1': 'Disabled' // 停用
    },
    sys_show_hide: {
      '0': 'Show', // 显示
      '1': 'Hide' // 隐藏
    }
  }
}
