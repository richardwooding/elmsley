on click
  set loan to the current record
  set items to query "item" where tag is loan.itemTag limit 1
  if items is empty then
    notify "There is no item " & loan.itemTag
    return
  end if
  go to items[0]
end click
