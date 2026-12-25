# pal tab completion in zsh (source this file from ~/.zshrc).

# Tab completion from `pal complete --zsh`: command words, then each argument's values and the command's options;
# a first line @dirs asks for folders (space open).
# The words before the cursor go in unquoted (as pal will see them), -C dir included, so it completes for that dir.
_pal() {
  local -a specs
  case ${words[CURRENT-1]} in
    -C) _directories; return ;;
    --prefill) return 1 ;;
  esac
  specs=("${(@f)$(command pal complete --zsh ${(Q)words[2,CURRENT-1]} 2>/dev/null)}")
  specs=(${specs:#})
  local ret=1
  if [[ ${specs[1]} == @dirs ]]; then  # a folder: zsh's own path completion
    shift specs
    _path_files -/ && ret=0
  fi
  (( $#specs )) || return ret
  _describe -t pal 'pal' specs && ret=0
  return ret
}
(( $+functions[compdef] )) && compdef _pal pal
