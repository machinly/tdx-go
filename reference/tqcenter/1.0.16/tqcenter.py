import json
import ctypes
import numpy as np
import pandas as pd
import weakref
import sys
import os
import shutil
from pathlib import Path
from typing import Dict, List, Optional
from collections import defaultdict
from datetime import datetime
import re
import atexit
import inspect

import threading

'''
    Version: 1.0.16
    2026-07-24
'''

global_dll_path = Path(__file__).resolve().parents[1] / 'TPythClient.dll'
dll = ctypes.CDLL(str(global_dll_path))

# 设置DLL函数的返回类型
dll.InitConnect.restype = ctypes.c_char_p           # 初始化 获取id
dll.GetTdxDataStr.restype=ctypes.c_char_p           # 获取通达信数据接口（通用接口，参数不同功能不同）
dll.TdxFuncMain.restype=ctypes.c_char_p             # 通达信内部函数调用入口
dll.GetOrderStr.restype=ctypes.c_char_p             # 下单接口 
dll.SetMsgToMain.restype=ctypes.c_char_p            # 发送数据给客户端
dll.GetProDataInStr.restype=ctypes.c_char_p         # 获取专业数据
dll.Register_DataTransferFunc.restype=None          # 注册外套回调函数



# 统一校验支持的代码后缀
SUPPORTED_STOCK_SUFFIXES = {
    'SZ', 'SH', 'BJ',
    'US', 'HK', 'NQ',
    'SZO', 'SHO',
    'CSI', 'CNI',
    'HG', 'HI',
    'CFF', 'SHF', 'DCE', 'CZC', 'INE', 'GFE',
    'CFFO', 'CZCO', 'DCEO', 'SHFO', 'GFEO',
    'OF','QHZ'
}

# "市场#代码"格式使用的市场编号映射
MARKET_NUM_BY_SUFFIX = {
    'SZ': '0',
    'SH': '1',
    'BJ': '2',
    'US': '74',
    'HK': '31',
    'NQ': '44',
    'SZO': '9',
    'SHO': '8',
    'CSI': '62',
    'CNI': '102',
    'HG': '38',
    'CFF': '47',
    'SHF': '30',
    'DCE': '29',
    'CZC': '28',
    'INE': '30',
    'GFE': '66',
    'CFFO': '7',
    'CZCO': '4',
    'DCEO': '5',
    'SHFO': '6',
    'GFEO': '67',
    'HI': '27',
    'OF': '33',
    '0': '0',
    '1': '1',
    '2': '2'
}
SUPPORTED_MARKET_NUMBERS = set(MARKET_NUM_BY_SUFFIX.values())


def _is_valid_symbol_code(symbol: str) -> bool:
    """统一校验证券代码, 支持A股, 港股, 美股, 期货, 期权, 指数, 基金"""
    if not isinstance(symbol, str):
        return False

    symbol = symbol.strip()
    if not symbol or '.' not in symbol:
        return False

    code_part, suffix = symbol.rsplit('.', 1)
    suffix = suffix.upper()

    if suffix not in SUPPORTED_STOCK_SUFFIXES:
        return False

    # 代码主体仅允许字母数字, 兼容股票, 期货, 期权编码
    if not code_part or not re.fullmatch(r'[0-9A-Za-z-]+', code_part):
        return False

    # SH, SZ, BJ保持6位纯数字规则
    if suffix in {'SH', 'SZ', 'BJ'}:
        return code_part.isdigit() and len(code_part) == 6

    return True

def _convert_time_format(start_time):
    """
    将起始时间转换为标准格式

    Args:
        start_time (str): 起始时间，格式为 YYYYMMDD 或 YYYYMMDDHHMMSS

    Returns:
        str: 格式化后的时间，格式为 YYYY-MM-DD HH:MM:SS

    Raises:
        ValueError: 当输入格式不正确时
    """
    if not start_time:
        return ''
    # 根据输入长度判断时间格式
    if len(start_time) == 8:  # YYYYMMDD
        dt = datetime.strptime(start_time, '%Y%m%d')
    elif len(start_time) == 14:  # YYYYMMDDHHMMSS
        dt = datetime.strptime(start_time, '%Y%m%d%H%M%S')
    else:
        raise ValueError("时间格式不正确，应为 YYYYMMDD 或 YYYYMMDDHHMMSS")

    # 转换为目标格式
    return dt.strftime('%Y-%m-%d %H:%M:%S')

def convert_or_validate(data):
    """
    如果输入是list，则根据后缀(SZ=0, SH=1, BJ=2)转换为“0#600000|1#600001|2#600002”格式的字符串
    如果输入是字符串，则验证是否符合指定格式
    
    Args:
        data: list或str类型的数据
        
    Returns:
        str: 转换后的字符串或验证结果
    """
    # 定义后缀到编号的映射
    suffix_map = MARKET_NUM_BY_SUFFIX
    
    if isinstance(data, list):
        # 处理列表转换
        result = []
        for item in data:
            if not isinstance(item, str):
                print(f"无效的元素类型: {item}，仅支持字符串代码")
                return ""
            # 分割代码和后缀
            if '.' not in item:
                print(f"无效的格式: {item}，需要包含后缀(.SZ/.SH/.BJ等)")
                return ""
            
            code, suffix = item.split('.', 1)
            suffix_upper = suffix.upper()
            if suffix_upper not in suffix_map:
                print(f"后缀暂不支持: {suffix}")
                return ""

            # 将后缀转换为市场编号
            num = suffix_map[suffix_upper]
            result.append(f"{num}#{code}")
        
        return "|".join(result)
    
    elif isinstance(data, str):
        # 验证字符串格式
        parts = data.split("|")
        
        # 检查是否包含所有必要的部分
        if len(parts) < 1:
            return ""
        
        # 检查每个部分的格式
        for part in parts:
            if '#' not in part:
                return ""
            
            num, code = part.split('#', 1)
            
            # 检查编号是否有效
            # 检查市场编号是否有效
            if num not in SUPPORTED_MARKET_NUMBERS:
                return ""

            # 代码主体保持字母数字, A股市场编号保持6位纯数字
            if not re.fullmatch(r'[0-9A-Za-z-]+', code):
                return ""
            if num in {'0', '1', '2'} and (not code.isdigit() or len(code) != 6):
                return ""
        
        return data
    
    else:
        # 不支持的类型
        print("输入必须是list或str类型")
        return ""
    
def market_str_to_int_market(data:str = ''):
    """
    将字符串对应的市场转为int类型
    """
    # 定义后缀到编号的映射
    suffix_map = {
        'AG': 0,
        'QH': 2, 
        'HK': 3,
        'US': 4,
        'NQ': 5,
        'QQ': 6,
        'ZZ': 7,
        'OF': 8,
        'ZS': 9,
        'OJ': 10
    }
    
    if data.upper() in suffix_map:
        return suffix_map[data.upper()]
    return 0
    
    
def get_python_version_number() -> int:
    """
    获取当前Python版本号，提取主、次版本拼接为数字（如3.13.7返回313）
    
    Returns:
        int: 主+次版本拼接的数字
    """
    version_info = sys.version_info
    major_str = str(version_info.major) 
    minor_str = str(version_info.minor)  
    version_num = int(major_str + minor_str) 
    
    return version_num

def get_warn_struct_str(stock_list:        List[str] = [],
                  time_list:         List[str] = [],
                  price_list:        List[str] = [],
                  close_list:        List[str] = [],
                  volum_list:        List[str] = [],
                  bs_flag_list:      List[str] = [],
                  warn_type_list:    List[str] = [],
                  reason_list:       List[str] = [],
                  count:        int  = 1) -> str:
    """
    获取预警结构字符串
    """
    # 1. 仅校验stock_list非空
    if not stock_list:
        raise ValueError("stock_list????")

    # 2. 校验必须满足count长度的列表
    required_lists = {
        "stock_list": stock_list,
        "price_list": price_list,
        "close_list": close_list,
        "volum_list": volum_list
    }
    for name, lst in required_lists.items():
        if len(lst) < count:
            raise ValueError(f"{name}元素数量不足（当前{len(lst)}，需要{count}）")
        
    time_list = [_convert_time_format(time_str) for time_str in time_list]
    # 3. 补全其他列表
    current_time = datetime.now().strftime("%Y-%m-%d %H:%M:%S")
    # 补全warn_time（缺则补当前时间）
    filled_warn_time = time_list[:count] + [current_time] * max(0, count - len(time_list))
    # 补全bs_flag（缺则补2）
    filled_bs_flag = bs_flag_list[:count] + ["2"] * max(0, count - len(bs_flag_list))
    # 补全warn_type（缺则补-1）
    filled_warn_type = warn_type_list[:count] + ["-1"] * max(0, count - len(warn_type_list))
    # 补全reason（缺则补空字符串）
    filled_reason = reason_list[:count] + [""] * max(0, count - len(reason_list))

    # 4. 截取每个列表的前count个元素
    parts = [
        ",".join(stock_list[:count]),
        ",".join(filled_warn_time),
        ",".join(price_list[:count]),
        ",".join(close_list[:count]),
        ",".join(volum_list[:count]),
        ",".join(filled_bs_flag),
        ",".join(filled_warn_type),
        ",".join(filled_reason)
    ]

    # 5. 拼接结果（不同元素用||分隔）
    return "|".join(parts)
        
def get_bt_struct_str(time_list:         List[str] = [],
                      data_list:       List[List[str]] = [],
                      count:        int  = 1) -> str:
    """
    获取回测结构字符串
    """
    # 1. 校验time_list长度
    if len(time_list) < count:
        raise ValueError(f"time_list长度不足（当前{len(time_list)}，需至少{count}）")

    time_list = [_convert_time_format(time_str) for time_str in time_list]
    # 2. 处理data_list：补全、截取、格式校验
    filled_data = data_list[:count] + ['0'] * max(0, count - len(data_list))  # 不足补0
    num_pattern = re.compile(r'^-?[0-9.]+$')  # 匹配纯数字（含整数/浮点数）
    processed_data = []
    
    for item in filled_data:
        truncated = item[:16]  # 取前16位
        for item2 in truncated:
            if not num_pattern.match(item2):
                raise ValueError(f"data_list元素非法：{truncated}（需为纯数字字符串）")
        processed_data.append(",".join(truncated))  # 重新拼接（保证格式统一）

    # 3. 按新格式拼接最终字符串
    time_part = ",".join(time_list[:count])  # time_list元素用","拼接
    data_part = ",,".join(processed_data)   # data_list元素整体用",,"拼接
    final_str = f"{time_part}|{data_part}"  # 最终time和data用||分隔

    return final_str

def check_stock_code_format(input_data):
    """仅校验证券代码入参是否非空，不再限制代码格式"""
    if not input_data:
        print("输入不能为空")
        return False

    if isinstance(input_data, str):
        return bool(input_data.strip())
    if isinstance(input_data, list):
        if not input_data:
            print("输入列表不能为空")
            return False
        if any(not isinstance(item, str) or not item.strip() for item in input_data):
            print("输入列表包含空代码")
            return False
        return True

    print("输入必须是str或list[str]")
    return False

def is_callback_func(func):
    """
    判断入参是否为 on_data(datas) 格式的函数
    """
    # 校验是否为可调用对象
    if not callable(func):
        return False
    
    try:
        # 获取函数的参数签名
        sig = inspect.signature(func)
        params = list(sig.parameters.values())
        
        # 筛选必填参数（无默认值、非*/*kwargs的参数）
        required_params = []
        for param in params:
            # 排除可变位置参数(*args)、可变关键字参数(**kwargs)
            if param.kind in (inspect.Parameter.VAR_POSITIONAL, inspect.Parameter.VAR_KEYWORD):
                continue
            if param.default is inspect.Parameter.empty:
                required_params.append(param)
        
        # 校验必填参数数量为1（核心规则）
        if len(required_params) != 1:
            return False
        return True
    
    except (ValueError, TypeError):
        return False
    
def _json_loads_with_errorid_guard(payload):
    """统一解析JSON并拦截ErrorId=20, 命中后立即终止程序"""
    obj = json.loads(payload)
    if isinstance(obj, dict) and str(obj.get("ErrorId", "")) == "20":
        err_msg = obj.get("Error") or obj.get("Msg") or "ErrorId=20"
        print(f"检测到 ErrorId=20, 程序终止: {err_msg}")
        try:
            tq.close()
        except Exception:
            pass
        raise SystemExit(f"TQ接口返回ErrorId=20: {err_msg}")
    return obj



def _call_rpc_json_paged(dll_func, run_id: int, request_json: Dict, timeout_ms: int):
    """调用RPC接口并自动拼接分页返回"""
    json_str = json.dumps(request_json, ensure_ascii=False).encode('utf-8')
    ptr = dll_func(run_id, json_str, timeout_ms)
    if ptr is None or len(ptr) == 0:
        return None

    first_obj = _json_loads_with_errorid_guard(ptr)
    if not isinstance(first_obj, dict) or not first_obj.get("TPythPaged"):
        return first_obj

    token = first_obj.get("page_token", "")
    total_pages = int(first_obj.get("total_pages", 1))
    chunks = [first_obj.get("page_data", "")]
    for page_index in range(1, total_pages):
        page_req = {
            "id": run_id,
            "_tpyth_page_token": token,
            "_tpyth_page_index": page_index
        }
        page_str = json.dumps(page_req, ensure_ascii=False).encode('utf-8')
        page_ptr = dll_func(run_id, page_str, timeout_ms)
        if page_ptr is None or len(page_ptr) == 0:
            raise ValueError("分页数据读取失败")
        page_obj = _json_loads_with_errorid_guard(page_ptr)
        if not isinstance(page_obj, dict) or not page_obj.get("TPythPaged"):
            raise ValueError("分页数据格式错误")
        chunks.append(page_obj.get("page_data", ""))

    return _json_loads_with_errorid_guard(''.join(chunks))

def _merge_kline_value(target: Dict, source: Dict):
    """合并K线分页数据, 按字段数组追加"""
    if not isinstance(source, dict):
        return
    for stock, stock_data in source.items():
        if not isinstance(stock_data, dict):
            target[stock] = stock_data
            continue
        if stock not in target or not isinstance(target.get(stock), dict):
            target[stock] = {}
        target_data = target[stock]
        for field, values in stock_data.items():
            if isinstance(values, list):
                target_data.setdefault(field, [])
                target_data[field].extend(values)
            elif field not in target_data:
                target_data[field] = values


def _call_kline_json_all_pages(dll_func, run_id: int, request_json: Dict, timeout_ms: int):
    """调用K线接口并按股票游标自动拼接, stock_page_index表示起始股票下标"""
    first_req = dict(request_json)
    first_req["stock_page_index"] = 0
    first_req.setdefault("stock_page_size", 100)
    first_obj = _call_rpc_json_paged(dll_func, run_id, first_req, timeout_ms)
    if not isinstance(first_obj, dict) or not first_obj.get("KlinePaged"):
        return first_obj

    result = dict(first_obj)
    result["Value"] = {}
    result.pop("KlineTotal", None)
    errors = {}

    page_obj = first_obj
    current_stock_page_index = int(first_req.get("stock_page_index", 0) or 0)
    next_stock_page_index = int(first_obj.get("next_stock_page_index", 0) or 0)
    has_more = bool(first_obj.get("has_more", False))

    while True:
        if not isinstance(page_obj, dict):
            break

        value = page_obj.get("Value", {})
        if isinstance(value, dict):
            result["Value"].update(value)
        if isinstance(page_obj.get("Errors"), dict):
            errors.update(page_obj["Errors"])

        has_more = bool(page_obj.get("has_more", False))
        next_stock_page_index = int(page_obj.get("next_stock_page_index", 0) or 0)
        if not has_more:
            break
        if next_stock_page_index <= current_stock_page_index:
            raise ValueError("K线分页游标未前进, 请确认TPyth与tqcenter版本一致")

        req = dict(request_json)
        req["stock_page_index"] = next_stock_page_index
        req.setdefault("stock_page_size", first_req.get("stock_page_size", 100))
        current_stock_page_index = next_stock_page_index
        page_obj = _call_rpc_json_paged(dll_func, run_id, req, timeout_ms)

    if errors:
        result["Errors"] = errors
    result["has_more"] = False
    result["next_stock_page_index"] = next_stock_page_index
    return result

def _call_pro_data_json_all_pages(dll_func, run_id: int, request_json: Dict, timeout_ms: int):
    """调用专业数据接口并按股票页自动拼接"""
    first_req = dict(request_json)
    first_req.setdefault("stock_page_index", 0)
    first_obj = _call_rpc_json_paged(dll_func, run_id, first_req, timeout_ms)
    if not isinstance(first_obj, dict) or not first_obj.get("ProDataPaged"):
        return first_obj

    result = dict(first_obj)
    result["Value"] = {}
    errors = {}
    stock_total_pages = int(first_obj.get("stock_total_pages", 1) or 1)
    for stock_page_index in range(stock_total_pages):
        page_obj = first_obj if stock_page_index == 0 else None
        if page_obj is None:
            req = dict(request_json)
            req["stock_page_index"] = stock_page_index
            page_obj = _call_rpc_json_paged(dll_func, run_id, req, timeout_ms)
        if not isinstance(page_obj, dict):
            continue
        value = page_obj.get("Value", {})
        if isinstance(value, dict):
            result["Value"].update(value)
        if isinstance(page_obj.get("Errors"), dict):
            errors.update(page_obj["Errors"])

    if errors:
        result["Errors"] = errors
    return result

def process_tdx_formula_arg(formula_arg: str) -> list:
    """
    转换公式入参格式，将逗号分隔的数字字符串转换为数字列表，最多处理前16个元素
    """
    str_list = formula_arg.split(',')
    
    result_list = []
    for item in str_list:
        if len(result_list) >= 16:
            break
        
        stripped_item = item.strip()
        
        if not stripped_item:  # 处理空元素
            result_list.append(None)
        else:
            try:
                number = float(stripped_item)
                result_list.append(number)
            except ValueError:
                raise ValueError(f"元素 '{item}' 不是有效的数字格式")
    
    return result_list

class ConstMeta(type):
    def __setattr__(cls, name, value):
        raise AttributeError(f"不能修改类常量 {name}")

class tqconst(metaclass=ConstMeta):
    STOCK_BUY           = 0     # 买入
    STOCK_SELL          = 1     # 卖出
    
    CREDIT_BUY          = 0     # 担保品买入
    CREDIT_SELL         = 1     # 担保品卖出
    
    CREDIT_FIN_BUY      = 69    # 融资买入 
    CREDIT_SLO_SELL     = 70    # 融券卖出

    CREDIT_COV_BUY      = 71    # 买券还券
    CREDIT_STK_REPAY    = 76    # 卖券还款
    
    ETF_PURCHASE        = 45    # 基金申购
    ETF_REDEMPTION      = 46    # 基金赎回
    
    FUTURE_OPEN_LONG    = 101   # 期货开多
    FUTURE_OPEN_SHORT   = 102   # 期货开空
    FUTURE_CLOSE_LONG   = 103   # 期货平多
    FUTURE_CLOSE_SHORT  = 104   # 期货平空

    OPTION_OPEN_LONG    = 201   # 期权开多
    OPTION_OPEN_SHORT   = 202   # 期权开空
    OPTION_CLOSE_LONG   = 203   # 期权平多
    OPTION_CLOSE_SHORT  = 204   # 期权平空

    PRICE_MY    = 0 # 自填价格
    PRICE_SJ    = 1 # 市价
    PRICE_ZTJ   = 2 # 涨停价 / 笼子上限价（如果有）
    PRICE_DTJ   = 3 # 跌停价 / 笼子下限价（如果有）

    WTSTATUS_NULL    = 0    # 无效单
    WTSTATUS_NOCJ    = 1    # 未成交
    WTSTATUS_PARTCJ  = 2    # 部分成交
    WTSTATUS_ALLCJ   = 3    # 全部成交
    WTSTATUS_BCBC    = 4    # 部分撤单
    WTSTATUS_ALLCD   = 5    # 全部撤单
    
    def __setattr__(self, name, value):
        raise AttributeError(f"不能修改常量 {name}")

class tq:
    """TQ数据访问类，提供市场数据获取接口"""

    # 类变量，存储连接路径和资源
    _connection_path: str = ''
    _initialized    = False
    _reInitialized  = False

    run_id = -1
    run_mode = -1
    file_name = __file__
    dll_path = str(global_dll_path)

    # 添加finalizer相关
    _finalizer = None

    #是否已经将外套回调函数注册
    m_is_init_data_transfer = False
    #外套回调函数
    data_transfer = ctypes.CFUNCTYPE(None, ctypes.c_char_p)
    #订阅回调函数{run_id: {code: callback_func}}
    data_callback_func = defaultdict(dict)
    # 缓存前复权因子
    _forward_factor_cache = {}
    # 保护订阅列表与回调映射的并发访问
    _callback_lock = threading.RLock()

    # 订阅股票的列表
    _sub_hq_update = []

    @classmethod
    def _release(cls):
        if cls._initialized:
            dll.CloseConnect(cls.run_id, cls.run_mode)
            cls._initialized = False

    @classmethod
    def initialize(cls, 
                   path:str,
                   dll_path:str=''):
        cls._connection_path = path
        if dll_path: cls.dll_path = dll_path
        cls._auto_initialize()

        # 注册finalizer（如果尚未注册）
        if cls._finalizer is None:
            cls._finalizer = weakref.finalize(cls, cls._auto_close)
            # 同时注册atexit确保程序退出时清理
            atexit.register(cls._auto_close)

    @classmethod
    def _auto_close(cls):
        """关闭连接（线程安全版本）"""
        if cls._initialized:
            try:
                dll.CloseConnect(cls.run_id, cls.run_mode)
                cls._initialized = False
                print("TQ数据连接已关闭")
            except Exception as e:
                print(f"关闭连接时出错: {e}")

    @classmethod
    def close(cls):
        """手动关闭连接"""
        cls._auto_close()
        
        # 清理finalizer
        if cls._finalizer is not None and cls._finalizer.alive:
            cls._finalizer()

    # 析构方法
    def __del__(self):
        """实例析构时检查是否需要关闭类连接"""
        # 确保atexit已注册
        if not hasattr(tq, '_atexit_registered'):
            atexit.register(tq._auto_close)
            tq._atexit_registered = True
    
    @classmethod
    def _ensure_cleanup_registered(cls):
        """确保清理机制已注册"""
        if cls._finalizer is None:
            cls._finalizer = weakref.finalize(cls, cls._auto_close)
            atexit.register(cls._auto_close)
            # 设置标记，避免重复注册
            cls._atexit_registered = True

    @classmethod
    def _get_run_id(cls) -> int:
        """
        获取当前的run_id
        """
        if cls._initialized:
            return cls.run_id
        else:
            cls.close()
            raise RuntimeError("TQ数据接口未正确初始化")
        
    @classmethod
    def _reInitialize(cls):
        """重新初始化连接"""
        cls._initialized = False
        cls._reInitialized = True

    @classmethod
    def _auto_initialize(cls):
        """初始化连接"""
        if not cls._initialized:
            # 确保清理机制已注册
            cls._ensure_cleanup_registered()

            if len(cls._connection_path) <= 0:
                raise RuntimeError("TQ数据接口初始化失败: 连接路径为空，请先调用 tq.initialize(path)")
            try:
                arguments = sys.argv[1:]
                if len(arguments) == 2:
                    if arguments[0] == '--run_tdx':
                        cls.run_mode = int(arguments[1])
                cls.file_name = cls._connection_path.encode('utf-8')
                dll_path_str = cls.dll_path.encode('utf-8')
                ptr = dll.InitConnect(cls.file_name, dll_path_str, cls.run_mode, get_python_version_number(), cls._reInitialized)
                if len(ptr) <= 0:
                    raise RuntimeError("TQ数据接口初始化失败:启动TPythClient失败")
                else:
                    ptr = ptr.decode('utf-8')
                    ptr_json = _json_loads_with_errorid_guard(ptr)
                    if ptr_json.get('ErrorId') == '0' or ptr_json.get('ErrorId') == '12':
                        cls._reInitialized = False
                        cls.run_id = int(ptr_json.get('run_id', '-1'))
                        if ptr_json.get('ErrorId') == '12':
                            print(ptr_json.get('Error'))
                    else:
                        cls.run_id = -1
                        print(ptr_json.get('Error'))
                        if cls._reInitialized:
                            return
                if cls.run_id < 0:
                    raise RuntimeError("TQ数据接口初始化失败或已有同名策略运行")
                cls._initialized = True
                print(f"TQ数据接口初始化成功，使用路径: {cls._connection_path}")
            except Exception as e:
                raise RuntimeError("TQ数据接口初始化失败: 连接路径为空，请先调用 tq.initialize(path)")

            if not cls._initialized:
                raise RuntimeError(
                    "TQ数据接口初始化失败。请手动调用 tq.initialize(path) 初始化连接。\n"
                    "可能的路径包括：当前目录、上级目录或空字符串。"
                )

    # ======== 数据提取与准备 ========
    @staticmethod
    def price_df(df, price_col, column_names=None):
        if not isinstance(df, dict) or len(df) == 0:
            tq.close()
            raise ValueError(f"输入数据为空（类型：{type(df)}）")

        if price_col not in df:
            tq.close()
            available_fields = list(df.keys())
            raise ValueError(f"数据中不存在'{price_col}'字段！\n可用字段：{available_fields}")

        # 直接获取对应字段的DataFrame
        df_price = df[price_col].copy()

        # 确保索引是datetime类型
        if not isinstance(df_price.index, pd.DatetimeIndex):
            df_price.index = pd.to_datetime(df_price.index)

        # 排序索引
        df_price = df_price.sort_index()

        # 转换为数值类型
        df_price = df_price.apply(pd.to_numeric, errors='coerce')

        # 填充缺失值
        df_price = df_price.ffill().bfill()

        if df_price.isnull().any().any():
            null_cols = df_price.columns[df_price.isnull().any()].tolist()
            print(f"警告：价格数据存在无法填充的空值（股票：{null_cols}）")

        # 重命名列
        if column_names is not None and len(column_names) == len(df_price.columns):
            df_price.columns = column_names
        elif column_names is not None:
            print(f"警告：自定义列名数量（{len(column_names)}）与数据列数（{len(df_price.columns)}）不匹配")

        return df_price
    
    @staticmethod
    def print_to_tdx(df_list, sp_name="", xml_filename="", jsn_filenames=None, 
                        vertical=None, horizontal=None, height=None, table_names=None):
        """
        将多组因子DataFrame导出为通达信所需的 .xml, .jsn, 和 .sp 文件，并移动到指定目录。
        核心改进：
        1. 每组table对应独立的DataFrame和JSON文件（独立表头+独立数据）
        2. 显示函数调用时的运行时间（格式：YYYY-MM-DD HH:MM:SS）
        
        df_list: DataFrame列表，每组table对应1个DataFrame（必须与组数一致）
                每个DF要求：第一列是日期（datetime64[ns] 类型或字符串），后续列是指标/因子名称
        sp_name: 因子名称，用于生成.sp文件名
        xml_filename: 生成的xml文件名（含后缀）
        jsn_filenames: JSON文件名列表（每组对应1个JSON），数量必须与组数/df_list长度一致
                    例：horizontal=2 → jsn_filenames=["h2_1.jsn", "h2_2.jsn"]（2组→2个JSON）
        vertical: 纵向排列的table组数（int），每组=1个condpanel+1个gridctrl，hdirection="true"
        horizontal: 横向排列的table组数（int），每组=1个condpanel+1个gridctrl，hdirection="false"（优先级更高）
        height: 自定义gridctrl高度列表（可选），长度需等于组数
                例：height=["0.4", "0.6"] → 第1组grid=0.4，第2组grid=0.6；无此参数时自动计算（1/组数，最后一组为0）
        table_names: 列表标题名称列表（可选），长度需等于组数，优先使用该值作为列表标题；
                    若未传入，则使用jsn_filenames的文件名前缀（去掉.jsn后缀）
                    例：table_names=["回测结果统计", "回测交易明细"]
        """
        # ===================== 1. 参数初始化与严格校验 =====================
        # 校验df_list（核心：必须是列表且长度≥1）
        if not isinstance(df_list, list) or len(df_list) == 0:
            raise ValueError("❌ df_list必须是非空列表类型（每组对应1个DataFrame）！")
        for idx, df in enumerate(df_list):
            if not isinstance(df, pd.DataFrame) or df.empty:
                raise ValueError(f"❌ df_list第{idx+1}个元素必须是非空的DataFrame！")
        
        # 校验jsn_filenames
        if jsn_filenames is None:
            jsn_filenames = []
        if not isinstance(jsn_filenames, list) or len(jsn_filenames) == 0:
            raise ValueError("❌ jsn_filenames必须是非空列表类型！")
        
        # 确定排列方向、组数，并校验数量匹配
        if horizontal is not None and isinstance(horizontal, int) and horizontal >= 1:
            hdirection = "false"
            group_count = horizontal
        elif vertical is not None and isinstance(vertical, int) and vertical >= 1:
            hdirection = "true"
            group_count = vertical
        else:
            hdirection = "true"
            group_count = 1  # 默认1组
        
        # 关键校验：df_list长度 ≡ 组数 ≡ jsn_filenames长度
        if len(df_list) != group_count:
            raise ValueError(f"❌ df_list长度({len(df_list)})必须等于组数({group_count})！")
        if len(jsn_filenames) != group_count:
            raise ValueError(f"❌ jsn_filenames长度({len(jsn_filenames)})必须等于组数({group_count})！")
        
        # 校验height参数（长度需等于组数）
        custom_height = []
        if height is not None:
            if not isinstance(height, list) or len(height) != group_count:
                raise ValueError(f"❌ height参数必须是长度为{group_count}的列表（如height=['0.4', '0.6']）！")
            custom_height = [str(h) for h in height]
        
        # 处理table_names参数
        table_title_list = []
        if table_names is not None:
            if not isinstance(table_names, list) or len(table_names) != group_count:
                raise ValueError(f"❌ table_names长度({len(table_names)})必须等于组数({group_count})！")
            table_title_list = [name.strip() if isinstance(name, str) and name.strip() else "" for name in table_names]
        else:
            table_title_list = [""] * group_count
        
        # 生成最终的列表标题：优先用table_names，否则用jsn_filenames前缀
        final_table_titles = []
        for idx in range(group_count):
            if table_title_list[idx]:
                final_title = table_title_list[idx]
            else:
                jsn_name = jsn_filenames[idx]
                final_title = os.path.splitext(jsn_name)[0]
            final_table_titles.append(final_title)
        
        # 获取函数调用时的运行时间（核心新增）
        run_time = datetime.now().strftime("%Y-%m-%d %H:%M:%S")
        print(f"📌 函数运行时间：{run_time}")
        print(f"📌 列表标题配置：{final_table_titles}")

        # ===================== 2. 通达信路径配置 =====================
        # default_tdx_path = r'D:\new_tdx_test'
        
        
        current_dir = os.path.dirname(os.path.abspath(__file__))
        target_dir = os.path.dirname(os.path.dirname(current_dir))  # 等价于 parent.parent
        default_tdx_path=target_dir
        
        tdx_root_path = getattr(tq, 'tdx_path', default_tdx_path) if tq is not None else default_tdx_path
        print(f"ℹ️ 通达信根目录路径: {tdx_root_path}")

        # ===================== 3. 生成XML文件（核心修改：移除日期筛选，显示运行时间） =====================
        xml_content = f'''<?xml version="1.0" encoding="gbk" ?>
    <root>
        <table X="0" Y="0" width="1" height="1" isleaf="false" hdirection="true">
            <table X="0" Y="0" width="1" height="1" isleaf="true" hdirection="true" name="branchpanel">
                <branchpanel hdirection="{hdirection}">

    '''
        
        current_table_id = 1  # table id从1开始递增
        auto_height_base = 1.0 / group_count  # 自动高度基数
        
        for group_idx in range(group_count):
            # 当前组的核心配置
            current_df = df_list[group_idx]
            current_jsn = jsn_filenames[group_idx]
            is_last_group = (group_idx == group_count - 1)
            current_title = final_table_titles[group_idx]  # 当前组的列表标题
            
            # -------- 生成当前组的condpanel（移除日期筛选，显示运行时间） --------
            cond_id = current_table_id
            xml_content += f'''
                        <table X="0" Y="-1" width="1" height="36" isleaf="true" id="{cond_id}" name="condpanel">
                            <condpanel>
                                <ctrls rowcount="1" frameline="10">
                                    <ctrl rowindex="0" index="1" text="{current_title}" type="static" hoffset="10" align="L" width="120" fontsize="-14"></ctrl>	
                                    <ctrl rowindex="0" index="2" text="运行时间：{run_time}" type="static" hoffset="10" align="L" width="200" fontsize="-14"></ctrl>
                                    <ctrl rowindex="0" index="97" text="导出" type="button" hoffset="5" align="R" width="50" bindparam="$M_EXP" fontsize="-14"></ctrl>
                                    <ctrl rowindex="0" index="98" text="刷新" type="button" hoffset="5" align="R" width="50" bindparam="IDOK" fontsize="-14"></ctrl>
                                    <ctrl rowindex="0" index="99" text="" type="statnote" hoffset="5" align="R" width="80" fontsize="-14"><statnote format="共%d条"/></ctrl>
                                </ctrls>
                            </condpanel>
                        </table>

    '''
            # -------- 生成当前组的gridctrl（数据展示面板） --------
            current_table_id += 1
            grid_id = current_table_id
            
            # 计算grid高度
            if custom_height:
                grid_h = custom_height[group_idx]
            else:
                grid_h = 0 if is_last_group else auto_height_base
            
            xml_content += f'''
                        <table X="0" Y="-1" width="1" height="{grid_h}" isleaf="true" id="{grid_id}" name="gridctrl">
                            <gridctrl >
                                <gridcols fixednum="1" rowchgmsg="true" postslave="true" showtip="1" defsort="date" expandfull="1">
                                    
    '''
            # 生成当前组的列头
            sp_names = current_df.columns[1:].tolist()
            for j, fname in enumerate(sp_names, 1):
                col_name = f"code_g{group_idx+1}_t1_{j}"
                xml_content += f'\t\t\t\t\t\t\t\t<gridcol name="{col_name}" caption="{fname}" visible="true" filter="true" align="R" headalign="R" width="120" datatype="S"/>\n'

            xml_content += f'''							</gridcols>
                                <datasource  reqformat="11"  condid="{cond_id}" name="" body="list/{current_jsn}"/>
                            </gridctrl>
                        </table>


    '''
            current_table_id += 1

        # 闭合XML标签
        xml_content += f'''			</branchpanel>
            </table>
        </table>
    </root>'''

        # 写入XML文件
        with open(xml_filename, "w", encoding="gbk") as f:
            f.write(xml_content)
        print(f"✅ XML 文件生成完成：{xml_filename}（列表标题：{final_table_titles}）")

        # ===================== 4. 生成JSON文件（保留原有逻辑） =====================
        json_dir = os.path.join(tdx_root_path, r"T0002\cloud_cache\list")
        os.makedirs(json_dir, exist_ok=True)
        
        for g_idx in range(group_count):
            current_df = df_list[g_idx]
            jsn_file = jsn_filenames[g_idx]
            
            # 生成列头
            col_header = ["date"] + [f"code_g{g_idx+1}_t1_{j}" for j, _ in enumerate(current_df.columns[1:], 1)]
            
            # 生成数据行
            data_rows = []
            for _, row in current_df.iterrows():
                # 日期处理
                date_str = row.iloc[0].strftime("%Y-%m-%d") if pd.api.types.is_datetime64_any_dtype(current_df.iloc[:, 0]) else str(row.iloc[0])
                # 数值处理
                vals = []
                for v in row.iloc[1:]:
                    try:
                        vals.append(float(v))
                    except (TypeError, ValueError):
                        vals.append(str(v) if pd.notna(v) else "")
                data_rows.append([date_str] + vals)
            
            # 写入JSON
            with open(jsn_file, "w", encoding="utf-8") as f:
                json.dump([{"colheader": col_header, "data": data_rows}], f, ensure_ascii=False, indent=2)
            
            # 移动到通达信目录
            jsn_target = os.path.join(json_dir, jsn_file)
            if os.path.exists(jsn_target):
                os.remove(jsn_target)
            shutil.move(jsn_file, jsn_target)

        # ===================== 5. 移动XML文件 =====================
        xml_dir = os.path.join(tdx_root_path, r"T0002\cloud_cfg")
        os.makedirs(xml_dir, exist_ok=True)
        xml_target = os.path.join(xml_dir, xml_filename)
        if os.path.exists(xml_target):
            os.remove(xml_target)
        shutil.move(xml_filename, xml_target)
        print(f"✅ XML文件移动完成：{xml_filename} → {xml_target}")

        # ===================== 6. 生成SP文件（新增运行时间记录） =====================
        pad_dir = os.path.join(tdx_root_path, r"T0002\pad")
        os.makedirs(pad_dir, exist_ok=True)
        sp_file = f"{sp_name}.sp" if sp_name else "python.sp"
        sp_path = os.path.join(pad_dir, sp_file)
        sp_content = f'''[DEAFULTGP]
    Name={sp_name}
    ShowName=
    CmdNum=2
    UnitNum=1
    KeyGuyToExtern=0
    ForceUseDS=0
    PadMaxCx=0
    PadMaxCy=0
    PadHelpStr=运行时间：{run_time}  # 记录运行时间
    PadHelpUrl=
    HasProcessBtn=0
    UnSizeMode=0
    HQGridNoCode=0
    crTipWord=0
    FixedSwitchMode=0
    AutoFitMode=0
    UserPadFlag=0
    RelType=0
    RelType2=0
    RelType1For2=0
    RelType2For1=0
    CTPGroupType=0
    AutoSize=0
    HideAreaByUnitStr=
    GPSetCode_Code1=1_688318.SH

    [STEP0]
    SplitWhich=-1
    UnitStr=BigData终端组件
    UnitStr_Long=
    UnitDesc=运行时间：{run_time}
    UnitGlStr=
    UnitInClass1=
    UnitType=ZDBIGDATA_UNIT
    UnitStyle=ZST_BIG
    HowToSplit=0
    SplitRatio=100.0000
    ShowGpNo=1
    IsLocked=0
    Fixed_Width=0
    Fixed_Height=0
    Hided_Width=0
    Hided_Height=0
    IsCurrent=1
    OneCanShowSwitch=0
    ShowRefreshBtn=0
    SwitchBarPos=1
    SwitchBarScheme=2
    CollapseFlag=0
    FoldArrowFlag=0
    CfgName={xml_filename.split('.')[0]}
    '''
        with open(sp_path, "w", encoding="gbk") as f:
            f.write(sp_content)
        print(f"✅ SP文件生成完成：{sp_file} → {sp_path}")

    @classmethod
    def _data_callback_transfer(cls, data_str):
        data_str = data_str.decode('utf-8')
        data_json = _json_loads_with_errorid_guard(data_str)
        codes = data_json['Code']

        with cls._callback_lock:
            run_id = cls._get_run_id()
            callback_map = cls.data_callback_func.get(run_id)
            if callback_map is None:
                print("未注册run_id对应的回调函数:", run_id)
                return None
            callback = callback_map.get(codes)

        if callback is None:
            print("未注册该代码对应的回调函数:", codes)
            return None
        return callback(data_str)
        
    @classmethod
    def _normalize_field_list(cls, field_list: Optional[List]) -> List[str]:
        """归一化字段列表, 将仅包含空字符串/空白的输入视为未传字段筛选"""
        if not field_list:
            return []

        normalized = []
        for item in field_list:
            if item is None:
                continue
            field = str(item).strip()
            if field:
                normalized.append(field)

        return normalized

    @classmethod
    def filter_dict_by_fields(cls, data: Dict = {}, field_list: List = []) -> Dict:
        """
        根据指定的字段列表筛选字典中的键值对（不区分大小写）

        Args:
            data: 原始字典数据
            field_list: 需要保留的字段列表（大小写不敏感）

        Returns:
            筛选后的新字典（保留原始键名的大小写）
        """
        normalized_fields = cls._normalize_field_list(field_list)
        if not normalized_fields:
            return data.copy() if isinstance(data, dict) else data

        # 创建小写键到原始键的映射
        key_lower_map = {key.lower(): key for key in data.keys()}

        # 筛选字段（不区分大小写）
        filtered_data = {}
        for field in normalized_fields:
            field_lower = field.lower()
            if field_lower in key_lower_map:
                original_key = key_lower_map[field_lower]
                filtered_data[original_key] = data[original_key]

        return filtered_data
    @classmethod
    def get_market_data(cls,
                        field_list: List[str] = [],
                        stock_list: List[str] = [],
                        period: str = '',
                        start_time: str = '',
                        end_time: str = '',
                        count: int = -1,
                        dividend_type: Optional[str] = None,
                        fill_data: bool = True) -> Dict:

        # 初始化连接
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)
        # stimeD = time.time()

        # 快速参数验证
        if not stock_list:
            cls.close()
            raise ValueError("必传参数缺失：stock_list不能为空")

        if not period:
            cls.close()
            raise ValueError("必传参数缺失：period不能为空")

        # 周期校验
        valid_periods = ['5m', '15m', '30m', '1h', '1d', '1w', '1mon', '1m', '10m', '45d', '1q', '1y']
        if period.lower() not in valid_periods:
            return {'error': -5, 'msg': f'周期格式错误：{period}（支持{valid_periods}）'}

        # 除权类型保留原始字符串, 由TPyth统一解析
        if dividend_type is None:
            dividend_type = 'none'
        # 股票代码格式校验
        if not cls._check_stock_code_format_batch(stock_list):
            cls.close()
            raise ValueError(f"{stock_list}异常")

        # 修复时间参数处理逻辑
        if count > 0:
            # count模式：只需要end_time，start_time应该为空
            if not end_time:
                end_time = datetime.now().strftime('%Y%m%d%H%M%S')
            start_time_fmt = ''
            end_time_fmt = _convert_time_format(end_time) if end_time else ''
        else:
            # 如果没有提供end_time，使用当前时间
            if not end_time:
                end_time = datetime.now().strftime('%Y%m%d%H%M%S')
                
            start_time_fmt = _convert_time_format(start_time)
            end_time_fmt = _convert_time_format(end_time)

        # 预编码参数
        # period_bytes = period.encode('utf-8')
        # start_bytes = start_time_fmt.encode('utf-8') if start_time_fmt else b''
        # end_bytes = end_time_fmt.encode('utf-8') if end_time_fmt else b''

        # 获取数据
        all_data = cls._fetch_market_data_batch(
            stock_list, period, start_time_fmt, end_time_fmt, 
            dividend_type, count, timeout_ms=600000
        )

        # 快速格式化
        if period == 'tick':
            result_data = cls._fast_format_tick_data(all_data, field_list)
        else:
            result_data = cls._fast_format_kline_data(all_data, stock_list, fill_data)

        # 筛选字段
        if field_list:
            field_map = {k.lower(): k for k in result_data.keys()}
            selected_fields = []
            for f in field_list:
                lower_f = f.lower()
                if lower_f in field_map:
                    selected_fields.append(field_map[lower_f])
                else:
                    print(f"警告：请求字段'{f}'在结果中不存在，已忽略该字段")
            return {f: result_data[f].copy() for f in selected_fields}
        else:
            return {k: v.copy() for k, v in result_data.items() if k != "ErrorId"}
            

    @classmethod
    def _check_stock_code_format_batch(cls, stock_list):
        """批量校验证券代码列表是否非空"""
        return bool(stock_list) and all(isinstance(stock, str) and bool(stock.strip()) for stock in stock_list)

    @classmethod
    def _fetch_market_data_batch(cls, stock_list, period, start_time_fmt, end_time_fmt, 
                                dividend_type, count, timeout_ms=60000):
        """批量获取市场数据"""
        all_data = {}
        if not stock_list:
            return all_data

        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 1,
                "stock_list": stock_list,
                "start_time": start_time_fmt,
                "end_time": end_time_fmt,
                "period": period,
                "dividend_type": dividend_type,
                "count": count,
                "stock_page_index": 0,
                "stock_page_size": 100
            }
            data_dict = _call_kline_json_all_pages(dll.GetTdxDataStr, cls._get_run_id(), code_json, timeout_ms)
            if data_dict.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
                return all_data
            if data_dict.get("ErrorId") != "0":
                return all_data

            value_dict = data_dict.get("Value", {})
            if not isinstance(value_dict, dict):
                return all_data

            for stock in stock_list:
                stock_data = value_dict.get(stock)
                if isinstance(stock_data, dict):
                    all_data[stock] = stock_data
        except Exception:
            cls._reInitialize()

        return all_data
    @classmethod
    def _calculate_forward_factors_from_dividends(cls, df_factors: pd.DataFrame, price_series: pd.Series) -> pd.Series:
        """
        从除权除息数据计算前复权因子的调整系数
        返回的是从旧到新的调整系数，键为事件发生日期
        """
        if df_factors.empty or price_series.empty:
            return pd.Series()

        # 按日期正序排列（从旧到新）
        df_sorted = df_factors.sort_index(ascending=True).copy()

        # 初始化调整系数字典
        adjust_dict = {}

        # 获取价格数据的所有日期
        price_dates = price_series.index

        # 遍历所有除权除息事件
        for date in df_sorted.index:
            if date not in price_dates:
                continue

            row = df_sorted.loc[date]

            # 获取前一日的价格
            prev_date_idx = price_dates.get_loc(date) - 1
            if prev_date_idx < 0:
                continue

            prev_date = price_dates[prev_date_idx]
            prev_close = price_series.iloc[prev_date_idx]

            if prev_close <= 0:
                continue

            # 提取分红送股信息
            bonus_per_10 = row['Bonus']  # 每10股分红
            bonus_per_share = bonus_per_10 / 10.0  # 每股分红
            share_bonus_ratio = row['ShareBonus'] / 10.0  # 送股比例
            allotment_ratio = row['Allotment'] / 10.0  # 配股比例
            allot_price = row['AllotPrice']  # 配股价

            # 计算除权除息价
            # 除权价 = (前收盘价 - 现金分红) / (1 + 送股比例 + 转增比例)
            denominator = 1 + share_bonus_ratio + allotment_ratio
            if denominator <= 0:
                denominator = 1.0

            ex_right_price = (prev_close - bonus_per_share) / denominator

            # 计算调整系数
            # 调整系数 = 除权除息价 / 前收盘价
            adjust_ratio = ex_right_price / prev_close

            # 将调整系数关联到事件发生日期
            adjust_dict[date] = adjust_ratio

        # 创建调整系数序列
        adjust_series = pd.Series(adjust_dict)

        return adjust_series.sort_index()


    @classmethod
    def _fast_format_kline_data(cls, all_data: Dict, stock_list: List[str], fill_data: bool) -> Dict:
        if not all_data:
            return {}

        # 极速构建时间索引
        all_timestamps = set()
        for stock_data in all_data.values():
            dates = stock_data.get('Date', [])
            if dates:
                times = stock_data.get('Time', [])
                for i, date in enumerate(dates):
                    if i < len(times) and times[i] not in ("0", "000000", "0000"):
                        all_timestamps.add(f"{date}{int(times[i]):06d}")
                    else:
                        all_timestamps.add(date)

        if not all_timestamps:
            return {}

        sorted_ts = sorted(all_timestamps)
        time_index = pd.DatetimeIndex([datetime.strptime(ts, '%Y%m%d%H%M%S' if len(ts)>8 else '%Y%m%d') for ts in sorted_ts])
        ts_to_idx = {ts: i for i, ts in enumerate(sorted_ts)}
        n_time = len(time_index)

        # 批量处理字段
        fields = set().union(*(d.keys() for d in all_data.values())) - {'Date', 'Time', 'ErrorId', 'Value'}
        result = {}
        
        for field in fields:
            # 使用numpy数组直接操作   
            data_arr = np.full((n_time, len(stock_list)), np.nan, dtype=np.float64)
            
            for s_idx, stock in enumerate(stock_list):
                if stock in all_data and field in all_data[stock]:
                    data = all_data[stock]
                    dates = data.get('Date') or []
                    values = data.get(field) or []
                    times = data.get('Time') or []
                    
                    # 极速数据处理
                    indices, vals = [], []
                    for i, date in enumerate(dates):
                        if i < len(values):
                            ts = f"{date}{int(times[i]):06d}" if i<len(times) and times[i] not in ("0", "000000", "0000") else date
                            if ts in ts_to_idx:
                                try:
                                    v = float(values[i]) if values[i] else np.nan
                                    if not np.isnan(v):
                                        indices.append(ts_to_idx[ts])
                                        vals.append(v)
                                except (TypeError, ValueError):
                                    continue
                    
                    if indices:
                        data_arr[indices, s_idx] = vals
                        
                        if fill_data:
                            col = data_arr[:, s_idx] 
                            mask = ~np.isnan(col)
                            if mask.any():  # 列中至少有一个非NaN值才执行填充
                                idx_arr = np.where(mask, np.arange(len(col)), 0)
                                np.maximum.accumulate(idx_arr, out=idx_arr)
                                col[:] = col[idx_arr]
            
            result[field] = pd.DataFrame(data_arr, index=time_index, columns=stock_list)
    
        return result





    @classmethod
    def _fast_format_tick_data(cls, all_data: Dict, field_list: List[str]) -> Dict:
        """优化版tick数据格式化"""
        field_list = cls._normalize_field_list(field_list)
        result = {}

        for stock, stock_data in all_data.items():
            if 'Date' in stock_data and 'Time' in stock_data:
                dates = stock_data['Date']
                times = stock_data['Time']
                
                # 批量处理时间戳
                timestamps = []
                for i, date in enumerate(dates):
                    time_val = times[i] if i < len(times) else "0"
                    if time_val not in ["0", "000000"]:
                        timestamps.append(f"{date}{int(time_val):06d}")
                    else:
                        timestamps.append(date)
                
                # 筛选字段
                if field_list:
                    selected_fields = [f for f in field_list if f in stock_data and f not in ['Date', 'Time', 'ErrorId']]
                else:
                    selected_fields = [f for f in stock_data.keys() if f not in ['Date', 'Time', 'ErrorId']]
                
                if selected_fields and timestamps:
                    # 创建结构化数组（优化版）
                    dtype = [('datetime', 'U14')]
                    for field in selected_fields:
                        sample = stock_data[field][0] if stock_data[field] else "0"
                        sample_str = str(sample)
                        dtype.append((field, np.float64 if '.' in sample_str else np.int32))
                    
                    arr = np.zeros(len(timestamps), dtype=dtype)
                    arr['datetime'] = timestamps
                    
                    for field in selected_fields:
                        if field in stock_data:
                            try:
                                arr[field] = pd.to_numeric(stock_data[field], errors='coerce')
                            except (TypeError, ValueError):
                                continue
                    
                    result[stock] = arr

        return result
    

    
    
        

    @classmethod
    def get_divid_factors(cls,
                          stock_code: str,
                          start_time: str = "",
                          end_time: str = "") -> pd.DataFrame:
        """获取除权除息数据"""
        cls._auto_initialize()

        if not stock_code:
            return pd.DataFrame()

        if not end_time:
            end_time = datetime.now().strftime('%Y%m%d%H%M%S')
        
        if start_time:
            start_time = _convert_time_format(start_time)
        if end_time:
            end_time = _convert_time_format(end_time)

        timeout_ms = 10000

        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 4,
                "stock_code": stock_code,
                "start_time": start_time,
                "end_time": end_time
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if ptr is None or len(ptr) == 0:
                return pd.DataFrame()
            result_str = ptr.decode('utf-8')
        except Exception:
            cls._reInitialize()
            return pd.DataFrame()

        try:
            data_dict = _json_loads_with_errorid_guard(result_str)

            if data_dict.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if data_dict.get("ErrorId") != "0":
                return pd.DataFrame()

            dates = data_dict.get("Date", [])
            types = data_dict.get("Type", [])
            values = data_dict.get("Value", [])

            if not dates:
                return pd.DataFrame()

            # 创建DataFrame
            bonus_list = []
            allot_price_list = []
            share_bonus_list = []
            allotment_list = []

            for value_item in values:
                if value_item and len(value_item) >= 4:
                    bonus_list.append(float(value_item[0]) if value_item[0] else 0.0)
                    allot_price_list.append(float(value_item[1]) if value_item[1] else 0.0)
                    share_bonus_list.append(float(value_item[2]) if value_item[2] else 0.0)
                    allotment_list.append(float(value_item[3]) if value_item[3] else 0.0)
                else:
                    bonus_list.append(0.0)
                    allot_price_list.append(0.0)
                    share_bonus_list.append(0.0)
                    allotment_list.append(0.0)

            df = pd.DataFrame({
                'Date': dates,
                'Type': types,
                'Bonus': bonus_list,
                'AllotPrice': allot_price_list,
                'ShareBonus': share_bonus_list,
                'Allotment': allotment_list
            })

            # 处理日期和索引
            df['Date'] = pd.to_datetime(df['Date'], format='%Y%m%d', errors='coerce')
            df = df.dropna(subset=['Date'])  # 删除无效日期
            df.set_index('Date', inplace=True)
            df.sort_index(inplace=True)

            # 根据时间区间进行切片 C接口的时间没有实际作用，返回的是所有权息数据
            start_ts = pd.Timestamp(start_time, tz=None)   # 与索引保持 naive 一致
            end_ts = pd.Timestamp(end_time, tz=None)
            if not start_time:
                mask = (df.index <= end_ts)
            else:
                mask = (df.index >= start_ts) & (df.index <= end_ts)
            df = df.loc[mask].copy()

            return df

        except json.JSONDecodeError:
            return pd.DataFrame()
    
    @classmethod
    def get_stock_info(cls,
                        stock_code:str, 
                        field_list: List = []) -> Dict:
        """获取基础财务数据"""
        # 初始化连接
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)

        if not check_stock_code_format(stock_code):
            cls.close()
            raise ValueError(f"{stock_code}异常")
        timeout_ms = 10000

        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 2,
                "stock_code": stock_code
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取详情失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取详情错误: {json_res.get('Error')}")
                return {}
            if field_list:
                json_res = cls.filter_dict_by_fields(json_res, field_list)
            return json_res
        except Exception as e:
            cls._reInitialize()
            print("获取详情异常")
            return {}
        
    @classmethod
    def get_market_snapshot(cls,
                    stock_code: str,
                    field_list: List = []) -> Dict:
        """获取市场快照数据"""
        # 初始化连接
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)
        
        if not check_stock_code_format(stock_code):
            tq.close()
            raise ValueError(f"{stock_code}异常")
        timeout_ms = 60000

        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 3,
                "stock_code": stock_code
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取市场快照数据失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取市场快照数据错误: {json_res.get('Error')}")
                return {}
            if field_list:
                json_res = cls.filter_dict_by_fields(json_res, field_list)
            return json_res
        except Exception as e:
            cls._reInitialize()
            print("获取市场快照数据异常")
            return {}
        
    @classmethod
    def send_message(cls,
                    msg_str: str) -> Dict:
        """策略管理输出字符串"""
        cls._auto_initialize()

        timeout_ms = 5000
        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 2,
                "msg_str": msg_str
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.SetMsgToMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("发送信息到主程序失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"发送信息到主程序错误: {json_res.get('Error')}")
                return {}
            return json_res
        except Exception:
            cls._reInitialize()
            print("发送信息到主程序异常")
            return {}

    @classmethod
    def send_file(cls,
                    file_path: str) -> Dict:
        """策略管理输出文件"""
        cls._auto_initialize()

        timeout_ms = 5000
        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 3,
                "file_path": file_path
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.SetMsgToMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("发送文件路径到主程序失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"发送文件路径到主程序错误: {json_res.get('Error')}")
                return {}
            return json_res
        except Exception:
            cls._reInitialize()
            print("发送文件路径到主程序异常")
            return {}

    @classmethod
    def send_warn(cls,
                  stock_list:        List[str] = [],
                  time_list:         List[str] = [],
                  price_list:        List[str] = [],
                  close_list:        List[str] = [],
                  volum_list:        List[str] = [],
                  bs_flag_list:      List[str] = [],
                  warn_type_list:    List[str] = [],
                  reason_list:       List[str] = [],
                  count:        int  = 1) -> Dict:
        """发送预警信息到主程序"""
        if count <= 0:
            cls.close()
            raise ValueError("发送预警参数错误：count必须大于0")

        cls._auto_initialize()

        if not check_stock_code_format(stock_list):
            tq.close()
            raise ValueError(f"{stock_list}异常")
        
        timeout_ms = 5000
        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 4,
                "stock_list": stock_list,
                "time_list": time_list,
                "price_list": price_list,
                "close_list": close_list,
                "volum_list": volum_list,
                "bs_flag_list": bs_flag_list,
                "warn_type_list": warn_type_list,
                "reason_list": reason_list,
                "count": count
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.SetMsgToMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("发送预警信息到主程序失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"发送预警信息到主程序错误: {json_res.get('Error')}")
                return {}
            return json_res
        except Exception:
            cls._reInitialize()
            print("发送预警信息到主程序异常")
            return {}

    @classmethod
    def send_bt_data(cls,
                     stock_code:          str  = '',
                     time_list:         List[str] = [],
                     data_list:         List[List[str]] = [],
                     count:        int  = 1) -> Dict:
        """策略管理输出回测数据"""
        if count <= 0:
            cls.close()
            raise ValueError("发送回测数据错误：count必须大于0")
        if not check_stock_code_format(stock_code):
            tq.close()
            raise ValueError(f"{stock_code}异常")

        cls._auto_initialize()
        timeout_ms = 5000
        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 5,
                "stock_code": stock_code,
                "time_list": time_list,
                "data_list": data_list,
                "count": count
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.SetMsgToMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("发送回测数据到主程序失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"发送回测数据到主程序错误: {json_res.get('Error')}")
                return {}
            return json_res
        except Exception:
            cls._reInitialize()
            print("发送回测数据到主程序异常")
            return {}

    @classmethod
    def send_user_block(cls,
                block_code: str = '',
                stock_list: List[str] = [],
                show: bool = False) -> Dict:
        """客户端添加自选股"""
        cls._auto_initialize()

        timeout_ms = 30000
        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 1,
                "block_code": block_code,
                "stock_list": stock_list,
                "show": 1 if show else 0
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.SetMsgToMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("发送自选股到主程序失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"发送自选股到主程序错误: {json_res.get('Error')}")
                return {}
            return json_res
        except Exception:
            cls._reInitialize()
            print("发送自选股到主程序异常")
            return {}


    @classmethod
    def get_sector_list(cls, list_type: int = 0) -> List:
        """获取板块列表"""
        # 初始化连接
        cls._auto_initialize()

        timeout_ms = 5000
        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 5,
                "list_type": list_type
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取板块列表失败: 返回空指针")
                return []
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取板块列表错误: {json_res.get('Error')}")
                return []
            if json_res['Value'] is None:
                return []
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("获取板块列表异常")
            return []
        
    @classmethod
    def get_user_sector(cls) -> List:
        """获取用户自选股板块列表"""
        # 初始化连接
        cls._auto_initialize()

        timeout_ms = 5000

        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 19
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取用户自选股板块列表失败: 返回空指针")
                return []
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取用户自选股板块列表错误: {json_res.get('Error')}")
                return []
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("获取用户自选股板块列表异常")
            return []
        
    @classmethod
    def get_stock_list_in_sector(cls,
                         block_code: str,
                         block_type: int = 0,
                         list_type: int = 0) -> List:
        """获取板块成分股"""
        # 初始化连接
        cls._auto_initialize()

        if block_type == 1:
            block_code  = "BKCODE." + block_code
        if block_type == 2:
            block_code  = "QH." + block_code
        timeout_ms = 5000

        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 6,
                "block_code": block_code,
                "block_type": block_type,
                "list_type": list_type
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取板块成分股失败: 返回空指针")
                return []
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取板块成分股错误: {json_res.get('Error')}")
                return []
            
            if json_res['Value'] is None:
                return []
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("获取板块成分股异常")
            return []


    @classmethod
    def _get_pro_data_json(cls, request_json: Dict, timeout_ms: int, fail_prefix: str, return_raw_on_json_error: bool = False) -> Optional[Dict]:
        """统一处理 GetProDataInStr 调用与返回解析"""
        try:
            data_dict = _call_pro_data_json_all_pages(dll.GetProDataInStr, cls._get_run_id(), request_json, timeout_ms)
            if data_dict is None:
                print(f"{fail_prefix}失败: 返回空指针")
                return None
        except json.JSONDecodeError as e:
            print(f"{fail_prefix}失败: JSON解析错误 - {e}")
            print(f"原始返回数据: {ptr}")
            if return_raw_on_json_error:
                return ptr
            return None

        if data_dict.get("ErrorId") in ["6", "7"]:
            cls._reInitialize()
        if data_dict.get("ErrorId") != "0":
            print(f"{fail_prefix}错误: {data_dict.get('Error')}")
            return None

        return data_dict

    @classmethod
    def get_financial_data(cls,
                            stock_list: List[str] = [], 
                            field_list: List[str] = [], 
                            start_time: str = '', 
                            end_time: str = '', 
                            report_type: str = 'report_time') -> Dict:
        """获取财务数据"""
        # 初始化连接
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)
        # 必填入参检查
        if not stock_list:
            cls.close()
            raise ValueError("必传参数缺失：stock_list不能为空，请提供代码列表")
        
        if not check_stock_code_format(stock_list):
            tq.close()
            raise ValueError(f"{stock_list}异常")

        if not end_time:
            end_time = datetime.now().strftime('%Y%m%d%H%M%S')

        # 格式化时间参数
        if start_time:
            start_time = _convert_time_format(start_time)
        if end_time:
            end_time = _convert_time_format(end_time)

        timeout_ms = 600000
        result_dict = {}    # 返回结果字典

        batch_json = {
            "id": cls._get_run_id(),
            "type": 1,
            "stock_list": stock_list,
            "table_list": field_list,
            "start_time": start_time,
            "end_time": end_time,
            "report_type": report_type
        }
        data_dict = cls._get_pro_data_json(batch_json, timeout_ms, "批量获取财务数据")
        if data_dict is None:
            return {}
        for stock, stock_value in data_dict.get("Value", {}).items():
            if isinstance(stock_value, dict):
                list_lengths = [len(v) for v in stock_value.values() if isinstance(v, list)]
                if list_lengths and len(set(list_lengths)) == 1:
                    result_dict[stock] = pd.DataFrame(stock_value)
                else:
                    result_dict[stock] = stock_value
        return result_dict

    @classmethod
    def get_financial_data_by_date(cls,
                                    stock_list: List[str] = [], 
                                    field_list: List[str] = [],  
                                    year: int = 0,
                                    mmdd: int = 0) -> Dict:
        """获取财务数据"""
        # 初始化连接
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)
        # 必填入参检查
        if not stock_list:
            cls.close()
            raise ValueError("必传参数缺失：stock_list不能为空，请提供代码列表")
        
        if not check_stock_code_format(stock_list):
            tq.close()
            raise ValueError(f"{stock_list}异常")

        timeout_ms = 600000

        batch_json = {
            "id": cls._get_run_id(),
            "type": 2,
            "stock_list": stock_list,
            "table_list": field_list,
            "year": year,
            "mmdd": mmdd
        }
        data_dict = cls._get_pro_data_json(batch_json, timeout_ms, "批量获取指定日期财务数据")
        if data_dict is None:
            return {}
        return data_dict.get("Value", {})

    @classmethod
    def get_gpjy_value(cls,
                        stock_list: List[str] = [], 
                        field_list: List[str] = [], 
                        start_time: str = '', 
                        end_time: str = '') -> Dict:
        """获取股票交易数据"""
        # 初始化连接
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)
        # 必填入参检查
        if not stock_list:
            cls.close()
            raise ValueError("必传参数缺失：stock_list不能为空，请提供代码列表")
        
        if not check_stock_code_format(stock_list):
            tq.close()
            raise ValueError(f"{stock_list}异常")

        if not end_time:
            end_time = datetime.now().strftime('%Y%m%d%H%M%S')

        # 格式化时间参数
        if start_time:
            start_time = _convert_time_format(start_time)
        if end_time:
            end_time = _convert_time_format(end_time)

        timeout_ms = 600000

        batch_json = {
            "id": cls._get_run_id(),
            "type": 3,
            "stock_list": stock_list,
            "table_list": field_list,
            "start_time": start_time,
            "end_time": end_time
        }
        data_dict = cls._get_pro_data_json(batch_json, timeout_ms, "批量获取股票交易数据")
        if data_dict is None:
            return {}
        return data_dict.get("Value", {})

    @classmethod
    def get_gpjy_value_by_date(cls,
                                stock_list: List[str] = [], 
                                field_list: List[str] = [],  
                                year: int = 0,
                                mmdd: int = 0) -> Dict:
        """获取股票交易数据"""
        # 初始化连接
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)
        # 必填入参检查
        if not stock_list:
            cls.close()
            raise ValueError("必传参数缺失：stock_list不能为空，请提供代码列表")
        
        if not check_stock_code_format(stock_list):
            tq.close()
            raise ValueError(f"{stock_list}异常")

        timeout_ms = 600000 # 10分钟超时

        batch_json = {
            "id": cls._get_run_id(),
            "type": 4,
            "stock_list": stock_list,
            "table_list": field_list,
            "year": year,
            "mmdd": mmdd
        }
        data_dict = cls._get_pro_data_json(batch_json, timeout_ms, "批量获取指定日期股票交易数据")
        if data_dict is None:
            return {}
        return data_dict.get("Value", {})

    @classmethod
    def get_bkjy_value(cls,
                        stock_list: List[str] = [], 
                        field_list: List[str] = [], 
                        start_time: str = '', 
                        end_time: str = '') -> Dict:
        """获取板块交易数据"""
        # 初始化连接
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)
        # 必填入参检查
        if not stock_list:
            cls.close()
            raise ValueError("必传参数缺失：stock_list不能为空，请提供代码列表")
        
        if not check_stock_code_format(stock_list):
            tq.close()
            raise ValueError(f"{stock_list}异常")

        if not end_time:
            end_time = datetime.now().strftime('%Y%m%d%H%M%S')

        # 格式化时间参数
        if start_time:
            start_time = _convert_time_format(start_time)
        if end_time:
            end_time = _convert_time_format(end_time)

        timeout_ms = 600000 # 10分钟超时
        result_dict = {}    # 返回结果字典

        batch_json = {
            "id": cls._get_run_id(),
            "type": 5,
            "stock_list": stock_list,
            "table_list": field_list,
            "start_time": start_time,
            "end_time": end_time
        }
        data_dict = cls._get_pro_data_json(batch_json, timeout_ms, "批量获取板块交易数据")
        if data_dict is None:
            return {}
        return data_dict.get("Value", {})

    @classmethod
    def get_bkjy_value_by_date(cls,
                                stock_list: List[str] = [], 
                                field_list: List[str] = [],  
                                year: int = 0,
                                mmdd: int = 0) -> Dict:
        """获取板块交易数据"""
        # 初始化连接
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)
        # 必填入参检查
        if not stock_list:
            cls.close()
            raise ValueError("必传参数缺失：stock_list不能为空，请提供代码列表")
        
        if not check_stock_code_format(stock_list):
            tq.close()
            raise ValueError(f"{stock_list}异常")

        timeout_ms = 600000 # 10分钟超时
        result_dict = {}    # 返回结果字典

        batch_json = {
            "id": cls._get_run_id(),
            "type": 6,
            "stock_list": stock_list,
            "table_list": field_list,
            "year": year,
            "mmdd": mmdd
        }
        data_dict = cls._get_pro_data_json(batch_json, timeout_ms, "批量获取指定日期板块交易数据")
        if data_dict is None:
            return {}
        return data_dict.get("Value", {})

    @classmethod
    def get_scjy_value(cls,
                        field_list: List[str] = [], 
                        start_time: str = '', 
                        end_time: str = '') -> Dict:
        """获取市场交易数据"""
        # 初始化连接
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)

        if not end_time:
            end_time = datetime.now().strftime('%Y%m%d%H%M%S')

        # 格式化时间参数
        if start_time:
            start_time = _convert_time_format(start_time)
        if end_time:
            end_time = _convert_time_format(end_time)

        timeout_ms = 600000 # 10分钟超时
        try:
            stock_json = {  "id" : cls._get_run_id(),
                            "type": 7,
                            "code": "999999.SH",
                            "table_list": field_list,
                            "start_time": start_time,
                            "end_time": end_time}
            data_dict = cls._get_pro_data_json(stock_json,
                                               timeout_ms,
                                               "获取市场交易数据",
                                               return_raw_on_json_error=True)
            if data_dict is None:
                return {}
            if isinstance(data_dict, (bytes, bytearray)):
                return data_dict
            return data_dict['Value']

        except Exception as e:
            cls._reInitialize()
            print(f"获取市场交易数据异常: {e}")
            import traceback
            traceback.print_exc()
            return {}
    
    @classmethod
    def get_scjy_value_by_date(cls,
                                field_list: List[str] = [],  
                                year: int = 0,
                                mmdd: int = 0) -> Dict:
        """获取市场交易数据"""
        # 初始化连接
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)

        timeout_ms = 600000 # 10分钟超时
        try:
            stock_json = {  "id" : cls._get_run_id(),
                            "type": 8,
                            "code": "999999.SH",
                            "table_list": field_list,
                            "year": year,
                            "mmdd": mmdd}
            data_dict = cls._get_pro_data_json(stock_json,
                                               timeout_ms,
                                               "获取市场交易数据",
                                               return_raw_on_json_error=True)
            if data_dict is None:
                return {}
            if isinstance(data_dict, (bytes, bytearray)):
                return data_dict
            return data_dict['Value']

        except Exception as e:
            cls._reInitialize()
            print(f"获取市场交易数据异常: {e}")
            import traceback
            traceback.print_exc()
            return {}
    
    @classmethod
    def get_gp_one_data(cls,
                        stock_list: List[str] = [], 
                        field_list: List[str] = []) -> Dict:
        """获取股票单个数据"""
        # 初始化连接
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)
        # 必填入参检查
        if not stock_list:
            cls.close()
            raise ValueError("必传参数缺失：stock_list不能为空，请提供代码列表")
        
        if not check_stock_code_format(stock_list):
            tq.close()
            raise ValueError(f"{stock_list}异常")

        timeout_ms = 600000 # 10分钟超时
        result_dict = {}    # 返回结果字典

        batch_json = {
            "id": cls._get_run_id(),
            "type": 9,
            "stock_list": stock_list,
            "table_list": field_list
        }
        data_dict = cls._get_pro_data_json(batch_json, timeout_ms, "批量获取股票单个数据")
        if data_dict is None:
            return {}
        return data_dict.get("Value", {})

    @classmethod
    def get_trading_calendar(cls,
                            market: str,
                            start_time: str,
                            end_time: str) -> List:
        """获取交易日历"""
        # 初始化连接
        cls._auto_initialize()
        
        # 格式化时间参数
        if start_time:
            start_time = _convert_time_format(start_time)
        if end_time:
            end_time = _convert_time_format(end_time)

        timeout_ms = 5000
        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 12,
                "market": market,
                "start_time": start_time,
                "end_time": end_time,
                "count": -1
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取交易日历失败: 返回空指针")
                return []
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取交易日历错误: {json_res.get('Error')}")
                return []
            return json_res.get("Date", [])
        except Exception as e:
            cls._reInitialize()
            print("获取交易日历异常")
            return []
        
    @classmethod
    def get_trading_dates(cls,
                            market: str,
                            start_time: str,
                            end_time: str,
                            count:int = -1) -> List:
        """获取交易日列表"""
        # 初始化连接
        cls._auto_initialize()
        
        # 格式化时间参数
        if start_time:
            start_time = _convert_time_format(start_time)
        if end_time:
            end_time = _convert_time_format(end_time)

        timeout_ms = 5000
        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 12,
                "market": market,
                "start_time": start_time,
                "end_time": end_time,
                "count": count
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取交易日历失败: 返回空指针")
                return []
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取交易日历错误: {json_res.get('Error')}")
                return []
            return json_res.get("Date", [])
        except Exception as e:
            cls._reInitialize()
            print("获取交易日历异常")
            return []

    @classmethod
    def get_stock_list(cls,
                       market = None,
                       list_type: int = 0) -> List:
        """获取股票列表"""
        # 初始化连接
        cls._auto_initialize()

        if not market:
            market = '5'
        timeout_ms = 60000

        try:
            code_json = {
                "id": cls._get_run_id(),
                "type": 0,
                "market": market,
                "list_type": list_type
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取股票列表失败: 返回空指针")
                return []
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取股票列表错误: {json_res.get('Error')}")
                return []

            if json_res['Value'] is None:
                return []
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("获取股票列表异常")
            return []
        

    @classmethod
    def subscribe_quote(cls, 
                        stock_code: str, 
                        period: str = '1d', 
                        start_time: str = '', 
                        end_time: str = '', 
                        count: int = 0, 
                        dividend_type: Optional[str] = None,  # 改为Optional类型
                        callback = None):
        """订阅单股行情数据回调 暂无实际功能"""
        # 初始化连接
        cls._auto_initialize()
        # 必填入参检查
        if not stock_code:
            cls.close()
            raise ValueError("必传参数缺失：stock_code不能为空，请提供证券代码")
        if not period:
            cls.close()
            raise ValueError("必传参数缺失：period不能为空，请指定数据周期（如'1d','1m','tick'等）")
        
        if not check_stock_code_format(stock_code):
            tq.close()
            raise ValueError(f"{stock_code}异常")

        # 时间参数检查：count<0时必须提供起始和结束时间
        if count < 0:
            if not start_time:
                cls.close()
                raise ValueError("必传参数缺失：start_time不能为空，当count<0时必须指定起始时间")
            if not end_time:
                cls.close()
                raise ValueError("必传参数缺失：end_time不能为空，当count<0时必须指定结束时间")

        # 转换时间格式
        if start_time:
            start_time = _convert_time_format(start_time)
        if end_time:
            end_time = _convert_time_format(end_time)

         # 如果未传入dividend_type，默认为'none'
        if dividend_type is None:
            dividend_type = 'none'

        # 转换除权类型
        dividend_type_map = {
            'none': 0,  # 不复权（默认）
            'front': 1,  # 前复权
            'back': 2  # 后复权
        }
        # 统一转为小写处理，增强容错性
        dividend_type_int = dividend_type_map.get(dividend_type.lower(), 0)

        # 判断回调函数是否合法
        if callback is None:
            cls.close()
            raise ValueError("回调函数不能为空，请提供有效的回调函数")

        # 注册外套回调函数
        if cls.m_is_init_data_transfer == False:
            CALLBACK_FUNC_TYPE = ctypes.CFUNCTYPE(None, ctypes.c_char_p)
            cls.data_transfer = CALLBACK_FUNC_TYPE(cls._data_callback_transfer)
            dll.Register_DataTransferFunc(cls._get_run_id(), cls.data_transfer)
            cls.m_is_init_data_transfer = True

        periodstr = period.encode('utf-8')

        with cls._callback_lock:
            cls.data_callback_func[cls._get_run_id()][stock_code] = callback
        try:
            timeout_ms = 5000
            ptr = dll.SubscribeGPData(cls._get_run_id(), codestr, startimestr, endtimestr, periodstr, 
            dividend_type_int, count, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                cls.close()
                raise ValueError(f"订阅{stock_code}失败: 返回空指针")
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") != "0":
                cls.close()
                raise ValueError(f"订阅{stock_code}失败: {json_res.get('Error')}")
            return result_str
        except Exception as e:
            cls.close()
            raise ValueError(f"订阅{stock_code}异常")
    
    @classmethod
    def subscribe_hq(cls, 
                     stock_list: List[str] = [], 
                     callback = None):
        """订阅单股行情更新"""
        # 初始化连接
        cls._auto_initialize()
        # 必填入参检查
        if not stock_list:
            cls.close()
            raise ValueError("必传参数缺失：stock_list不能为空，请提供证券代码")
        
        if not check_stock_code_format(stock_list):
            raise ValueError(f"{stock_list}异常")

        with cls._callback_lock:
            old_sub_hq_update = cls._sub_hq_update.copy()
            combined = list(set(cls._sub_hq_update) | set(stock_list))
            cls._sub_hq_update.clear()
            cls._sub_hq_update.extend(combined)

            if len(cls._sub_hq_update) > 100:
                cls._sub_hq_update.clear()
                cls._sub_hq_update.extend(old_sub_hq_update)
                raise ValueError("订阅数大于100")
        
        # 判断回调函数是否合法
        if is_callback_func(callback) == False:
            cls.close()
            raise ValueError("回调函数格式错误，请提供有效的回调函数")

        # 注册外套回调函数
        if cls.m_is_init_data_transfer == False:
            CALLBACK_FUNC_TYPE = ctypes.CFUNCTYPE(None, ctypes.c_char_p)
            cls.data_transfer = CALLBACK_FUNC_TYPE(cls._data_callback_transfer)
            dll.Register_DataTransferFunc(cls._get_run_id(), cls.data_transfer)
            cls.m_is_init_data_transfer = True

        try:
            timeout_ms = 5000
            code_json = {
                "id": cls._get_run_id(),
                "type": 102,
                "stock_list": stock_list,
                "sub_type": 0
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print(f"订阅{stock_list}失败: 返回空指针")
                return
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"订阅{stock_list}失败: {json_res.get('Error')}")
                return
            # 保存回调函数
            with cls._callback_lock:
                for stock in stock_list:
                    cls.data_callback_func[cls._get_run_id()][stock] = callback
            return result_str
        except Exception as e:
            cls._reInitialize()
            print(f"订阅{stock_list}异常")
            return

    @classmethod
    def unsubscribe_hq(cls, 
                     stock_list: List[str] = []):
        """订阅单股行情更新"""
        # 初始化连接
        cls._auto_initialize()
        # 必填入参检查
        if not stock_list:
            cls.close()
            raise ValueError("必传参数缺失：stock_list不能为空，请提供证券代码")
        
        if not check_stock_code_format(stock_list):
            raise ValueError(f"{stock_list}异常")

        b_set = set(stock_list)
        with cls._callback_lock:
            a_set = set(cls._sub_hq_update)
            old_sub_hq_update = cls._sub_hq_update.copy()
            cls._sub_hq_update.clear()
            cls._sub_hq_update.extend(a_set - b_set)

            if len(cls._sub_hq_update) > 100:
                cls._sub_hq_update.clear()
                cls._sub_hq_update.extend(old_sub_hq_update)
                raise ValueError("订阅数大于100")

        
        try:
            timeout_ms = 5000
            code_json = {
                "id": cls._get_run_id(),
                "type": 102,
                "stock_list": stock_list,
                "sub_type": 1
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print(f"取消订阅{stock_list}失败: 返回空指针")
                return
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"取消订阅{stock_list}失败: {json_res.get('Error')}")
                return
            
            #去掉对应保存的回调函数
            with cls._callback_lock:
                for run_id in list(cls.data_callback_func.keys()):  # 用list()避免遍历中修改字典导致的异常
                    stock_dict = cls.data_callback_func[run_id]
                    # 遍历需要删除的stock，若存在则删除
                    for stock in b_set:
                        if stock in stock_dict:
                            del stock_dict[stock]
            return result_str
        except Exception as e:
            cls._reInitialize()
            return(f"取消订阅{stock_list}异常")
        
    @classmethod
    def get_subscribe_hq_stock_list(cls):
        with cls._callback_lock:
            return list(cls._sub_hq_update)

    @classmethod
    def refresh_cache(cls,
                      market: str = 'AG',
                      force: bool = False):
        """刷新缓存行情"""
        # 初始化连接
        cls._auto_initialize()
        try:
            timeout_ms = 60000
            # market_int = market_str_to_int_market(market)
            code_json = {
                "id": cls._get_run_id(),
                "type": 16,
                "market": market,
                "force": force
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("刷新缓存行情失败: 返回空指针")
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"刷新缓存行情失败: {json_res.get('Error')}")
            return result_str
        except Exception as e:
            cls._reInitialize()
            return("刷新缓存行情异常")
        
    @classmethod
    def refresh_kline(cls,
                      stock_list: List[str] = [],
                      period: str = ''):
        """刷新K线缓存"""
        if not check_stock_code_format(stock_list):
            tq.close()
            raise ValueError(f"{stock_list}异常")
        cls._auto_initialize()

        # 周期校验
        valid_periods = ['1m', '5m', '1d']
        if period.lower() not in valid_periods:
            tq.close()
            raise ValueError(f'不支持{period},仅支持{valid_periods}')

        try:
            timeout_ms = 600000
            code_json = {
                "id": cls._get_run_id(),
                "type": 17,
                "stock_list": stock_list,
                "period": period
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("刷新数据缓存失败: 返回空指针")
                return
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"刷新K线缓存失败: {json_res.get('Error')}")
                return
            return result_str
        except Exception as e:
            cls._reInitialize()
            print("刷新数据缓存异常")
        
    @classmethod
    def download_file(cls,
                      stock_code: str = '',
                      down_time:str = '',
                      down_type:int = 1):
        """下载文件（10大股东，ETF申赎数据等）"""
        cls._auto_initialize()

        if not stock_code:
            stock_code = '688318.SH'
        if not down_time:
            down_time = datetime.now().strftime('%Y%m%d%H%M%S')
        
        down_time = _convert_time_format(down_time) if down_time else ''
        
        try:
            timeout_ms = 600000
            code_json = {
                "id": cls._get_run_id(),
                "type": 18,
                "stock_code": stock_code,
                "down_time": down_time,
                "down_type": down_type
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("下载文件失败: 返回空指针")
                return
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"下载文件失败: {json_res.get('Error')}")
                return
            return result_str
        except Exception as e:
            cls._reInitialize()
            print("下载文件异常")
        
    @classmethod
    def create_sector(cls,
                      block_code:str = '',
                      block_name:str = ''):
        '''创建自定义板块'''
        cls._auto_initialize()

        if not block_code:
           print("板块简称不能为空")
           return
        if not block_name:
            print("板块名称不能为空")
            return

        try:
            timeout_ms = 10000
            code_json = {
                "id": cls._get_run_id(),
                "type": 11,
                "block_code": block_code,
                "block_name": block_name
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.SetMsgToMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("创建板块失败: 返回空指针")
                return
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"创建板块失败: {json_res.get('Error')}")
            return result_str
        except Exception:
            cls._reInitialize()
            print("创建板块异常")
        
    @classmethod
    def delete_sector(cls,
                      block_code:str = ''):
        '''删除自定义板块'''
        cls._auto_initialize()

        if not block_code:
            print("板块简称不能为空")
            return

        try:
            timeout_ms = 10000
            code_json = {
                "id": cls._get_run_id(),
                "type": 12,
                "block_code": block_code
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.SetMsgToMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("删除板块失败: 返回空指针")
                return
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"删除板块失败: {json_res.get('Error')}")
            return result_str
        except Exception:
            cls._reInitialize()
            print("删除板块异常")
        
    @classmethod
    def rename_sector(cls,
                      block_code:str = '',
                      block_name:str = ''):
        '''重命名自定义板块'''
        cls._auto_initialize()

        if not block_code:
            print("板块简称不能为空")
            return
        if not block_name:
            print("板块名称不能为空")
            return

        try:
            timeout_ms = 10000
            code_json = {
                "id": cls._get_run_id(),
                "type": 13,
                "block_code": block_code,
                "block_name": block_name
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.SetMsgToMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("重命名板块失败: 返回空指针")
                return
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"重命名板块失败: {json_res.get('Error')}")
            return result_str
        except Exception:
            cls._reInitialize()
            print("重命名板块异常")
        
    @classmethod
    def clear_sector(cls,
                      block_code:str = ''):
        '''清空自定义板块'''
        cls._auto_initialize()

        if not block_code:
            print("板块简称不能为空")
            return

        try:
            timeout_ms = 10000
            code_json = {
                "id": cls._get_run_id(),
                "type": 14,
                "block_code": block_code
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.SetMsgToMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("清空板块失败: 返回空指针")
                return
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"清空板块失败: {json_res.get('Error')}")
            return result_str
        except Exception:
            cls._reInitialize()
            print("清空板块异常")

    @classmethod
    def get_kzz_info(cls,
                    stock_code:str = '',
                    field_list: List[str] = []):
        '''获取可转债基础信息'''
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)

        if not stock_code:
            cls.close()
            raise ValueError("可转债代码不能为空")
        
        try:
            timeout_ms = 60000
            code_json = {"id" : cls._get_run_id(),
                        "type": 8,
                        "stock_code": stock_code}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取可转债信息失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取可转债信息失败: {json_res.get('Error')}")
                return {}
            result = json_res["Value"][0]
            if field_list:
                result = cls.filter_dict_by_fields(result, field_list)
            return result
        except Exception as e:
            cls._reInitialize()
            print("获取可转债信息异常")
            return {}

    @classmethod
    def get_ipo_info(cls,
                    ipo_type:int = 0,
                    ipo_date:int = 0):
        '''获取新股申购信息'''
        cls._auto_initialize()
        try:
            timeout_ms = 10000
            code_json = {
                "id": cls._get_run_id(),
                "type": 9,
                "ipo_type": ipo_type,
                "ipo_date": ipo_date
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取新股申购信息失败: 返回空指针")
                return []
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取新股申购信息失败: {json_res.get('Error')}")
                return []
            return json_res["Value"]
        except Exception as e:
            cls._reInitialize()
            print("获取新股申购信息异常")
            return []
        
    @classmethod
    def formula_format_data(cls,
                    data_dict: Dict = {}):
        '''
        格式化通达信公式数据
        将get_market_data接口获取的数据格式化为通达信公式可识别的格式
        '''
        try: 
                required_indicators = ["Amount", "Volume", "Close", "Open", "High", "Low"]
                missing_indicators = [ind for ind in required_indicators if ind not in data_dict]
                if missing_indicators:
                    raise ValueError(f"原始数据缺少必要指标：{missing_indicators}。")
                
                for ind in required_indicators:
                    if not isinstance(data_dict[ind], pd.DataFrame):
                        raise ValueError(f"指标 {ind} 的值不是有效的Pandas DataFrame")
                
                amount_df = data_dict["Amount"]
                stock_codes = amount_df.columns.tolist()  # 所有股票代码
                all_dates = amount_df.index.sort_values()  # 统一排序后的时间索引
                n_dates = len(all_dates)  # 时间点数量
                n_stocks = len(stock_codes)  # 股票数量
                date_strs = np.array(all_dates.strftime('%Y-%m-%d %H:%M:%S'))
                
                for ind in ["Volume", "Close", "Open", "High", "Low"]:
                    df = data_dict[ind]
                    if not np.array_equal(df.columns.values, amount_df.columns.values):
                        raise ValueError(f"指标 {ind} 的股票列与Amount不一致，请检查数据")
                    if not np.array_equal(df.index.values, amount_df.index.values):
                        raise ValueError(f"指标 {ind} 的时间索引与Amount不一致，请检查数据")
                
                amount_arr = amount_df.values  # shape: (n_dates, n_stocks)
                volume_arr = data_dict["Volume"].values  # shape: (n_dates, n_stocks)
                close_arr = data_dict["Close"].values  # shape: (n_dates, n_stocks)
                open_arr = data_dict["Open"].values  # shape: (n_dates, n_stocks)
                high_arr = data_dict["High"].values  # shape: (n_dates, n_stocks)
                low_arr = data_dict["Low"].values  # shape: (n_dates, n_stocks)

                result_dict = {}
                for stock_idx in range(n_stocks):
                    stock_code = stock_codes[stock_idx]
                    
                    amount_vals = amount_arr[:, stock_idx]  # 该股票所有时间的Amount
                    volume_vals = volume_arr[:, stock_idx]  # 该股票所有时间的Volume
                    close_vals = close_arr[:, stock_idx]    # 该股票所有时间的Close
                    open_vals = open_arr[:, stock_idx]      # 该股票所有时间的Open
                    high_vals = high_arr[:, stock_idx]      # 该股票所有时间的High
                    low_vals = low_arr[:, stock_idx]        # 该股票所有时间的Low   
                    
                    stock_list = []
                    for date_idx in range(n_dates):
                        stock_list.append({
                            "Date": date_strs[date_idx],          # 从numpy数组取时间字符串
                            "Amount": round(float(amount_vals[date_idx]), 6),      # 从numpy数组取Amount值
                            "Volume": round(float(volume_vals[date_idx]), 6),      # 从numpy数组取Volume值
                            "Close": round(float(close_vals[date_idx]), 6),        # 从numpy数组取Close值
                            "Open": round(float(open_vals[date_idx]), 6),          # 从numpy数组取Open值
                            "High": round(float(high_vals[date_idx]), 6),          # 从numpy数组取High值
                            "Low": round(float(low_vals[date_idx]), 6)             # 从numpy数组取Low值
                        })
                    result_dict[stock_code] = stock_list
                
                return result_dict
        except Exception as e:
            print("格式化通达信公式数据异常")
            return {}
        
    @classmethod
    def formula_set_data(cls,
                    stock_code: str = '',
                    stock_period: str = '1d',
                    stock_data: List = [],
                    count: int = 1,
                    dividend_type: int = 0):
        '''设置通达信公式股票参数'''
        cls._auto_initialize()
        try:
            if count < 1:
                print("count应大于0")
                return {}
            if count > 24000:
                print("count应小于24000")
                return {}
            if not stock_data or len(stock_data) < count:
                print(f"设置通达信公式股票参数失败: stock_data为空或长度小于{count}")
                return {}
            stock_data = stock_data[:count]

            timeout_ms = 600000
            code_json = {  "id" : cls._get_run_id(),
                            "type": 0,
                            "stock_code": stock_code,
                            "stock_period": stock_period,
                            "stock_data": stock_data,
                            "count": count,
                            "dividend_type": dividend_type}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.TdxFuncMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("设置通达信公式股票参数失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"设置通达信公式股票参数失败: {json_res.get('Error')}")
                return {}
            return json_res
        except Exception as e:
            cls._reInitialize()
            print("设置通达信公式股票参数异常")
            return {} 
        
    @classmethod
    def formula_set_data_info(cls,
                    stock_code: str = '',
                    stock_period: str = '1d',
                    start_time: str = '',
                    end_time: str = '',
                    count: int = 0,
                    dividend_type: int = 0):
        '''设置通达信公式股票参数'''
        cls._auto_initialize()
        try:
            if count > 24000:
                print("stock_count应小于24000")
                return {}
            # 转换时间格式
            if count == 0:
                start_time = _convert_time_format(start_time) if start_time else ''
                end_time = _convert_time_format(end_time) if end_time else ''
                if not start_time and not end_time:
                    count = -1
            
            if count < -2:
                count = -2

            timeout_ms = 600000
            code_json = {  "id" : cls._get_run_id(),
                            "type": 1,
                            "stock_code": stock_code,
                            "stock_period": stock_period,
                            "start_time": start_time,
                            "end_time": end_time,
                            "count": count,
                            "dividend_type": dividend_type}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.TdxFuncMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("设置通达信公式股票参数失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"设置通达信公式股票参数失败: {json_res.get('Error')}")
                return {}
            return json_res
        except Exception as e:
            cls._reInitialize()
            print("设置通达信公式股票参数异常")
            return {}  
        
    @classmethod
    def formula_get_data(cls):
        '''设置通达信公式股票参数'''
        cls._auto_initialize()
        try:
            timeout_ms = 600000
            code_json = {  "id" : cls._get_run_id(),
                            "type": 2}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.TdxFuncMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("设置通达信公式股票参数失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"设置通达信公式股票参数失败: {json_res.get('Error')}")
                return {}
            return json_res
        except Exception as e:
            cls._reInitialize()
            print("设置通达信公式股票参数异常")
            return {}  

    @classmethod
    def tdx_formula(cls,
                    formula_type: int = 0,
                    formula_name: str = '',
                    formula_arg: str = '',
                    xsflag: int = -1):
        '''调用通达信公式'''
        cls._auto_initialize()
        try:
            timeout_ms = 60000
            formula_list = process_tdx_formula_arg(formula_arg)
            formula_json = {  "id" : cls._get_run_id(),
                            "type": 3,
                            "formula_type": formula_type,
                            "formula_name": formula_name,
                            "formula_arg": formula_list,
                            "xsflag": xsflag}
            json_str = json.dumps(formula_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.TdxFuncMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("调用通达信公式失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"调用通达信公式失败: {json_res.get('Error')}")
                return {}
            return json_res
        except Exception as e:
            cls._reInitialize()
            print("调用通达信公式异常")
            return {}     

    @classmethod
    def formula_zb(cls,
                        formula_name: str = '',
                        formula_arg: str = '',
                        xsflag: int = -1):   
        return cls.tdx_formula(formula_type=0,
                                formula_name=formula_name,
                                formula_arg=formula_arg,
                                xsflag=xsflag)
    
    @classmethod
    def formula_xg(cls,
                        formula_name: str = '',
                        formula_arg: str = ''):   
        return cls.tdx_formula(formula_type=1,
                                formula_name=formula_name,
                                formula_arg=formula_arg)
    
    @classmethod
    def formula_exp(cls,
                        formula_name: str = '',
                        formula_arg: str = ''):   
        return cls.tdx_formula(formula_type=2,
                                formula_name=formula_name,
                                formula_arg=formula_arg)
    
    @classmethod
    def get_more_info(cls,
                    stock_code:str = '',
                    field_list: List = []):
        '''获取股票更多信息'''
        cls._auto_initialize()
        field_list = cls._normalize_field_list(field_list)

        if not stock_code:
            print("股票代码不能为空")
            return {}

        try:
            timeout_ms = 60000
            code_json = {
                "id": cls._get_run_id(),
                "type": 20,
                "stock_code": stock_code
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取股票更多信息失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取股票更多信息失败: {json_res.get('Error')}")
                return {}
            if field_list:
                filtered_data = cls.filter_dict_by_fields(json_res["Value"], field_list)
                return filtered_data
            return json_res["Value"]
        except Exception as e:
            cls._reInitialize()
            print("获取股票更多信息异常")
            return {} 

    @classmethod
    def get_gb_info(cls,
                    stock_code:str = '',
                    date_list: List[str] = [],
                    count: int = 1):
        '''获取股票股本信息'''
        cls._auto_initialize()

        if not stock_code:
            print("股票代码不能为空")
            return {}
        if count < 1:
            print("count应大于0")
            return {}
        if not date_list or len(date_list) < count:
            print(f"date_list为空或长度小于{count}")
            return {}
        date_list = date_list[:count]
        try:
            timeout_ms = 10000
            gb_json = {     "id": cls._get_run_id(),
                            "type": 21,
                            "stock_code": stock_code,
                            "date_list": date_list,
                            "count": count,
                            "gb_type": 0}
            json_str = json.dumps(gb_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取股本信息失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取股本信息失败: {json_res.get('Error')}")
                return {}
            return json_res["Value"]
        except Exception as e:
            cls._reInitialize()
            print("获取股本信息异常")
            return {}
        
    @classmethod
    def get_gb_info_by_date(cls,
                    stock_code:str = '',
                    start_date: str = '',
                    end_date: str = ''):
        '''获取股票股本信息'''
        cls._auto_initialize()

        if not stock_code:
            print("股票代码不能为空")
            return {}

        if not end_date:
            end_date = datetime.now().strftime('%Y%m%d%H%M%S')
        start_date_fmt = _convert_time_format(start_date)
        end_date_fmt = _convert_time_format(end_date)

        try:
            timeout_ms = 10000
            gb_json = {     "id": cls._get_run_id(),
                            "type": 21,
                            "stock_code": stock_code,
                            "start_date": start_date_fmt,
                            "end_date": end_date_fmt,
                            "gb_type": 1}
            json_str = json.dumps(gb_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取股本信息失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取股本信息失败: {json_res.get('Error')}")
                return {}
            return json_res["Value"]
        except Exception as e:
            cls._reInitialize()
            print("获取股本信息异常")
            return {}
        
    @classmethod
    def formula_process_mul(cls,
                            formula_name: str = '',
                            formula_arg: str = '',
                            formula_type: int = 0,
                            return_count: int = 1,
                            return_date:bool = False,
                            xsflag: int = -1,
                            stock_list: List[str] = [],
                            stock_period: str = '1d',
                            start_time: str = '',
                            end_time: str = '',
                            count: int = 0,
                            dividend_type: int = 0):
        '''批量执行公式'''
        cls._auto_initialize()
        try:
            # 转换时间格式
            if count == 0 or count == -1:
                start_time = _convert_time_format(start_time) if start_time else ''
                end_time = _convert_time_format(end_time) if end_time else ''
                if not start_time and not end_time:
                    count = -1
            
            if count < -2:
                count = -2

            timeout_ms = 600000
            formula_list = process_tdx_formula_arg(formula_arg)
            code_json = {  "id" : cls._get_run_id(),
                            "type": 4,
                            "formula_name": formula_name,
                            "formula_arg": formula_list,
                            "formula_type": formula_type,
                            "xsflag": xsflag,
                            "return_count": return_count,
                            "return_date": return_date,
                            "stock_list": stock_list,
                            "stock_period": stock_period,
                            "start_time": start_time,
                            "end_time": end_time,
                            "count": count,
                            "dividend_type": dividend_type}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.TdxFuncMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("批量执行失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") not in ['0', '19']:
                print(f"批量执行失败: {json_res.get('Error')}")
                return {}
            if json_res.get("ErrorId") == '19':
                print(f"批量执行返回数据过大，无法完全返回。")
            return json_res
        except Exception as e:
            cls._reInitialize()    
            print("批量执行异常")
            return {}
        
    @classmethod
    def formula_process_mul_xg(cls,
                                formula_name: str = '',
                                formula_arg: str = '',
                                return_count: int = 1,
                                return_date:bool = False,
                                stock_list: List[str] = [],
                                stock_period: str = '1d',
                                start_time: str = '',
                                end_time: str = '',
                                count: int = 0,
                                dividend_type: int = 0):
        '''批量执行选股公式'''
        cls._auto_initialize()
        return cls.formula_process_mul(formula_name=formula_name,
                                        formula_arg=formula_arg,
                                        formula_type=1,
                                        return_count=return_count,
                                        return_date=return_date,
                                        stock_list=stock_list,
                                        stock_period=stock_period,
                                        start_time=start_time,
                                        end_time=end_time,
                                        count=count,
                                        dividend_type=dividend_type)
    
    @classmethod
    def formula_process_mul_zb(cls,
                                formula_name: str = '',
                                formula_arg: str = '',
                                return_count: int = 1,
                                return_date:bool = False,
                                xsflag: int = -1,
                                stock_list: List[str] = [],
                                stock_period: str = '1d',
                                start_time: str = '',
                                end_time: str = '',
                                count: int = 0,
                                dividend_type: int = 0):
        '''批量执行指标公式'''
        cls._auto_initialize()
        return cls.formula_process_mul(formula_name=formula_name,
                                        formula_arg=formula_arg,
                                        formula_type=0,
                                        xsflag=xsflag,
                                        return_count=return_count,
                                        return_date=return_date,
                                        stock_list=stock_list,
                                        stock_period=stock_period,
                                        start_time=start_time,
                                        end_time=end_time,
                                        count=count,
                                        dividend_type=dividend_type)

    @classmethod
    def formula_process_mul_exp(cls,
                                formula_name: str = '',
                                formula_arg: str = '',
                                return_count: int = 1,
                                return_date:bool = False,
                                xsflag: int = -1,
                                stock_list: List[str] = [],
                                stock_period: str = '1d',
                                start_time: str = '',
                                end_time: str = '',
                                count: int = 0,
                                dividend_type: int = 0):
        '''批量执行指标公式'''
        cls._auto_initialize()
        return cls.formula_process_mul(formula_name=formula_name,
                                        formula_arg=formula_arg,
                                        formula_type=2,
                                        xsflag=xsflag,
                                        return_count=return_count,
                                        return_date=return_date,
                                        stock_list=stock_list,
                                        stock_period=stock_period,
                                        start_time=start_time,
                                        end_time=end_time,
                                        count=count,
                                        dividend_type=dividend_type)

    @classmethod
    def get_trackzs_etf_info( cls, zs_code: str = ''):
        '''获取跟踪指数的ETF信息'''
        cls._auto_initialize()

        if not zs_code:
            print("指数代码不能为空")
            return {}

        try:
            timeout_ms = 60000
            code_json = {
                "id": cls._get_run_id(),
                "type": 22,
                "zs_code": zs_code
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取跟踪指数的ETF信息失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取跟踪指数的ETF信息失败: {json_res.get('Error')}")
                return {}
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("获取跟踪指数的ETF信息异常")
            return {}
        
    @classmethod
    def stock_account(cls,
                    account:str = '',
                    account_type: str = 'stock') -> int:
        '''获取交易账户句柄'''
        cls._auto_initialize()

        try:
            timeout_ms = 10000
            code_json = {  "id" : cls._get_run_id(),
                            "type": 0,
                            "account": account,
                            "account_type": account_type}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.GetOrderStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取交易账户句柄失败: 返回空指针")
                return -1
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取交易账户句柄失败: {json_res.get('Error')}")
                return -1
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("获取交易账户句柄异常")
            return -1

    @classmethod
    def query_stock_asset(cls, account_id:int = -1):
        '''查询股票账户资产信息'''
        cls._auto_initialize()

        if account_id is None or account_id < 0:
            print("账户ID无效")
            return {}

        try:
            timeout_ms = 10000
            code_json = {  "id" : cls._get_run_id(),
                            "type": 1,
                            "account_id": account_id}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.GetOrderStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("查询股票账户资产信息失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"查询股票账户资产信息失败: {json_res.get('Error')}")
                return {}
            return json_res
        except Exception as e:
            cls._reInitialize()
            print("查询股票账户资产信息异常")
            return {}
        
    @classmethod
    def query_stock_orders(cls, 
                           account_id:int = -1,
                           stock_code: str = '',
                           cancelable_only: bool = False):
        '''查询股票账户委托信息'''
        cls._auto_initialize()

        if account_id is None or account_id < 0:
            print("账户ID无效")
            return []
        

        try:
            timeout_ms = 10000
            code_json = {  "id" : cls._get_run_id(),
                            "type": 2,
                            "account_id": account_id,
                            "stock_code": stock_code,
                            "cancelable_only": cancelable_only}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.GetOrderStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("查询股票账户委托信息失败: 返回空指针")
                return []
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"查询股票账户委托信息失败: {json_res.get('Error')}")
                return []
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("查询股票账户委托信息异常")
            return []
        
    @classmethod
    def query_stock_positions(cls, account_id:int = -1):
        '''查询股票账户持仓信息'''
        cls._auto_initialize()

        if account_id is None or account_id < 0:
            print("账户ID无效")
            return []

        try:
            timeout_ms = 10000
            code_json = {  "id" : cls._get_run_id(),
                            "type": 3,
                            "account_id": account_id}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.GetOrderStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("查询股票账户持仓信息失败: 返回空指针")
                return []
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"查询股票账户持仓信息失败: {json_res.get('Error')}")
                return []
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("查询股票账户持仓信息异常")
            return []
    
    @classmethod
    def order_stock(cls,
                    account_id:int = -1,
                    stock_code:str = '', 
                    order_type:int = 0, 
                    order_volume:int = 0, 
                    price_type:int = 0, 
                    price:float = 0.0,
                    notify:int = 0):
        """下单接口"""
        # 初始化连接
        cls._auto_initialize()

        # 必填入参检查
        if account_id is None or account_id < 0:
            print("账户ID无效")
            return -1
        if not stock_code:
            print("必传参数缺失：stock_code不能为空，请提供证券代码")
            return -1
        
        if not check_stock_code_format(stock_code):
            print(f"{stock_code}异常")
            return -1

        try:
            timeout_ms = 10000
            code_json = {  "id" : cls._get_run_id(),
                            "type": 4,
                            "account_id": account_id,
                            "stock_code": stock_code,
                            "order_type": order_type,
                            "order_volume": order_volume,
                            "price_type": price_type,
                            "price": price,
                            "notify": notify}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.GetOrderStr(cls._get_run_id(), json_str, timeout_ms)

            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
                data_json = _json_loads_with_errorid_guard(result_str)
                if data_json.get("ErrorId") in ["6", "7"]:
                    cls._reInitialize()
                if data_json.get("ErrorId") != "0":
                    print(f"下单{stock_code}数据错误: {data_json}")
                    return -1
                return data_json
            return -1
        except Exception as e:
            print(f"下单{stock_code}数据异常: {e}")
            cls._reInitialize()    
            import traceback
            traceback.print_exc()
            return -1
        
    @classmethod
    def cancel_order_stock(cls,
                            account_id:int = -1,
                            stock_code:str = '',
                            order_id:str = ''):
        """撤单接口"""
        # 初始化连接
        cls._auto_initialize()

        # 必填入参检查
        if account_id is None or account_id < 0:
            print("账户ID无效")
            return -1
        if not order_id:
            print("必传参数缺失：order_id不能为空，请提供订单ID")
            return -1

        try:
            timeout_ms = 10000
            code_json = {  "id" : cls._get_run_id(),
                            "type": 5,
                            "account_id": account_id,
                            "stock_code": stock_code,
                            "order_id": order_id}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.GetOrderStr(cls._get_run_id(), json_str, timeout_ms)

            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
                data_json = _json_loads_with_errorid_guard(result_str)
                if data_json.get("ErrorId") in ["6", "7"]:
                    cls._reInitialize()
                if data_json.get("ErrorId") != "0":
                    print(f"撤单{order_id}数据错误: {data_json}")
                    return -1
                return data_json
            return -1
        except Exception as e:
            print(f"撤单{order_id}数据异常: {e}")
            cls._reInitialize()    
            import traceback
            traceback.print_exc()
            return -1
        
    @classmethod
    def get_relation(cls,
                     stock_code:str = ''):
        """获取股票所属板块信息"""
        cls._auto_initialize()
        if not stock_code:
            print("股票代码不能为空")
            return []
        try:
            timeout_ms = 10000
            code_json = {
                "id": cls._get_run_id(),
                "type": 23,
                "stock_code": stock_code
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取股票所属板块信息失败: 返回空指针")
                return []
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取股票所属板块信息失败: {json_res.get('Error')}")
                return []
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("获取股票所属板块信息异常")
            return []

    @classmethod
    def exec_to_tdx(cls, url:str = ''):
        '''在客户端调用功能或URL'''
        cls._auto_initialize()
        try:
            timeout_ms = 10000
            code_json = {"id" : cls._get_run_id(),
                         "type": 15,
                        "url": url}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.SetMsgToMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("调用通达信接口失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"调用通达信接口失败: {json_res.get('Error')}")
                return {}
            return json_res
        except Exception as e:
            cls._reInitialize()
            print("调用通达信接口异常")
            return {}

    @classmethod
    def get_pricevol(cls,
                     stock_list: List[str] = []):
        '''获取股票价格和成交量数据'''
        cls._auto_initialize()
        if not stock_list:
            print("股票列表不能为空")
            return {}
        try:
            timeout_ms = 60000
            code_json = {"id" : cls._get_run_id(),
                        "type": 24,
                        "stock_list": stock_list}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取股票价格和成交量数据失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取股票价格和成交量数据失败: {json_res.get('Error')}")
                return {}
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("获取股票价格和成交量数据异常")
            return {}

    @classmethod
    def formula_get_all(cls, 
                        formula_type: int = 0):
        '''获取通达信公式列表'''
        cls._auto_initialize()
        try:
            timeout_ms = 60000
            code_json = {  "id" : cls._get_run_id(),
                            "type": 5,
                            "formula_type": formula_type}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.TdxFuncMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取通达信公式列表失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取通达信公式列表失败: {json_res.get('Error')}")
                return {}
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("获取通达信公式列表异常")
            return {}
        
    @classmethod
    def formula_get_info(cls,formula_type: int = 0, formula_code: str = ''):
        '''获取通达信公式信息'''
        cls._auto_initialize()
        if not formula_code:
            print("公式代码不能为空")
            return {}
        try:
            timeout_ms = 60000
            code_json = {  "id" : cls._get_run_id(),
                            "type": 6,
                            "formula_type": formula_type,
                            "formula_code": formula_code}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.TdxFuncMain(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("获取通达信公式信息失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取通达信公式信息失败: {json_res.get('Error')}")
                return {}
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("获取通达信公式信息异常")
            return {}

    @classmethod
    def get_match_stkinfo(cls,key_word:str = ''):
        '''检索证券信息'''
        cls._auto_initialize()
        if not key_word:
            print("检索关键字不能为空")
            return {}
        try:
            timeout_ms = 60000
            code_json = {  "id" : cls._get_run_id(),
                            "type": 7,
                            "key_word": key_word}
            json_str = json.dumps(code_json, ensure_ascii=False)
            json_str = json_str.encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if len(ptr) > 0:
                result_str = ptr.decode('utf-8')
            else:
                print("检索证券信息失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(result_str)
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"检索证券信息失败: {json_res.get('Error')}")
                return {}
            return json_res['Value']
        except Exception as e:
            cls._reInitialize()
            print("检索证券信息异常")
            return {}

    @classmethod
    def get_exday_data(cls,
                     stock_code: str = '',
                     count: int = 1):
        '''获取日线统计数据'''
        cls._auto_initialize()
        if not stock_code or count <= 0:
            print("股票代码和个数不能为空")
            return []
        try:
            timeout_ms = 60000
            code_json = {
                "id": cls._get_run_id(),
                "type": 25,
                "stock_code": stock_code,
                "count": count
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if ptr is None or len(ptr) == 0:
                print("获取日线统计数据失败: 返回空指针")
                return []
            json_res = _json_loads_with_errorid_guard(ptr.decode('utf-8'))
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取日线统计数据失败: {json_res.get('Error')}")
                return []
            return json_res['Value']
        except Exception:
            cls._reInitialize()
            print("获取日线统计数据异常")
            return []

    @classmethod
    def get_zdt_data(cls,
                     stock_list: List[str] = []):
        '''获取股票涨跌停数据'''
        cls._auto_initialize()
        if not stock_list:
            print("股票列表不能为空")
            return {}
        try:
            timeout_ms = 60000
            code_json = {
                "id": cls._get_run_id(),
                "type": 26,
                "stock_list": stock_list
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            ptr = dll.GetTdxDataStr(cls._get_run_id(), json_str, timeout_ms)
            if ptr is None or len(ptr) == 0:
                print("获取股票涨跌停数据失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(ptr.decode('utf-8'))
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"获取股票涨跌停数据失败: {json_res.get('Error')}")
                return {}
            return json_res['Value']
        except Exception:
            cls._reInitialize()
            print("获取股票涨跌停数据异常")
            return {}

    @classmethod
    def send_source(cls,
                    py_code: str = '',
                    handle_type: int = 0):
        '''传递 TQ 量化 AI 源码，handle_type 为 0/1/2。'''
        cls._auto_initialize()
        if not py_code or handle_type not in (0, 1, 2):
            print("py_code 不能为空，handle_type 仅支持 0/1/2")
            return {}
        try:
            timeout_ms = 60000
            code_json = {
                "id": cls._get_run_id(),
                "type": 16,
                "py_code": py_code,
                "handle_type": handle_type
            }
            json_str = json.dumps(code_json, ensure_ascii=False).encode('utf-8')
            if len(json_str) > 9 * 1024 * 1024:
                print("传递 TQ 量化 AI 源码失败: 数据超过传输上限")
                return {}
            ptr = dll.SetMsgToMain(cls._get_run_id(), json_str, timeout_ms)
            if ptr is None or len(ptr) == 0:
                print("传递 TQ 量化 AI 源码失败: 返回空指针")
                return {}
            json_res = _json_loads_with_errorid_guard(ptr.decode('utf-8'))
            if json_res.get("ErrorId") in ["6", "7"]:
                cls._reInitialize()
            if json_res.get("ErrorId") != "0":
                print(f"传递 TQ 量化 AI 源码失败: {json_res.get('Error')}")
                return {}
            return json_res
        except Exception:
            cls._reInitialize()
            print("传递 TQ 量化 AI 源码异常")
            return {}











