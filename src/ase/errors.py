"""Exceções usadas pelo engine."""


class EngineError(Exception):
    """Erro genérico do engine (mensagem pensada para o usuário)."""


class CorruptionError(EngineError):
    """Os arquivos persistentes não estão no formato esperado."""
