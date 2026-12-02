import 'package:flutter/foundation.dart' show Uint8List, kIsWeb;
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_bloc/flutter_bloc.dart';
import 'package:image_picker/image_picker.dart';
import 'package:vaquita_mx/l10n/app_localizations.dart';
import 'package:vaquita_mx/l10n/localized_error.dart';
import 'package:vaquita_mx/src/api_client.dart';
import 'package:vaquita_mx/src/expense_allocation.dart';
import 'package:vaquita_mx/src/features/app/application/app_cubit.dart';
import 'package:vaquita_mx/src/models.dart';
import 'package:vaquita_mx/src/widgets/group_emoji_picker.dart';
import 'package:vaquita_mx/src/widgets/salary_inference_notice.dart';

part 'sheets/create_group_sheet.dart';
part 'sheets/add_expense_sheet.dart';
part 'sheets/expense_assistant_sheet.dart';
part 'sheets/sheet_handle.dart';

class NewGroupInput {
  const NewGroupInput(
      {required this.name,
      required this.memberNames,
      required this.members,
      required this.emoji,
      required this.visibility,
      required this.salarySplitEnabled});

  final String name;
  final List<String> memberNames;
  final List<Map<String, String>> members;
  final String emoji;
  final String visibility;
  final bool salarySplitEnabled;
}

class GroupMemberDraft {
  const GroupMemberDraft({required this.name, this.phone = ''});
  final String name;
  final String phone;
}

class NewExpenseInput {
  const NewExpenseInput({
    required this.description,
    required this.amountCents,
    required this.payerId,
    required this.payers,
    required this.participantIds,
    required this.splitMode,
    this.shares = const [],
    this.percentages = const [],
    this.splitOverpayment = true,
  });

  final String description;
  final int amountCents;
  final String payerId;
  final List<ExpensePayer> payers;
  final List<String> participantIds;
  final String splitMode;
  final List<ExpenseShare> shares;
  final List<ExpensePercentage> percentages;
  final bool splitOverpayment;
}

Future<NewGroupInput?> showCreateGroupSheet(
  BuildContext context, {
  List<AppContact> contacts = const [],
  bool allowShared = false,
}) {
  return showModalBottomSheet<NewGroupInput>(
    context: context,
    isScrollControlled: true,
    useSafeArea: true,
    builder: (_) =>
        _CreateGroupSheet(contacts: contacts, allowShared: allowShared),
  );
}

enum ReceiptImageSource { gallery, camera }

class PickedReceiptImage {
  const PickedReceiptImage({
    required this.bytes,
    required this.mimeType,
    required this.name,
  });

  final Uint8List bytes;
  final String mimeType;
  final String name;
}

typedef ReceiptPickerCallback = Future<PickedReceiptImage?> Function(
  ReceiptImageSource source,
);

Future<AssistantExpenseDraft?> showExpenseAssistantSheet(
  BuildContext context,
  ExpenseGroup group, {
  ReceiptPickerCallback? pickReceiptImage,
}) {
  return showModalBottomSheet<AssistantExpenseDraft>(
    context: context,
    isScrollControlled: true,
    useSafeArea: true,
    builder: (_) => _ExpenseAssistantSheet(
      group: group,
      pickReceiptImage: pickReceiptImage,
    ),
  );
}

Future<NewExpenseInput?> showAddExpenseSheet(
  BuildContext context,
  ExpenseGroup group, {
  Expense? initialExpense,
  AssistantExpenseDraft? assistantDraft,
}) {
  return showModalBottomSheet<NewExpenseInput>(
    context: context,
    isScrollControlled: true,
    useSafeArea: true,
    builder: (_) => _AddExpenseSheet(
      group: group,
      initialExpense: initialExpense,
      assistantDraft: assistantDraft,
    ),
  );
}
